package liaison

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// A crew's agents call ask_crew with their own projected ServiceAccount token, bound to the audience
// kubemoot-peers/<namespace>. The liaison does not verify that token: the Moot's door does, for the audience
// of its own namespace, and refuses anything else. The liaison only recognizes the audience, lets such a caller
// reach ask_crew and nothing else, and carries the token to the door in the namespace the audience names.

type peerAudienceKey struct{}

// peerAudiencePrefix is what every audience of a call between crews starts with: see identity.PeerAudience.
const peerAudiencePrefix = "kubemoot-peers/"

// peerNamespaceOf is the namespace the token's audience names, from the unverified payload of a JWT, or "". It
// must be a DNS label, since it becomes part of the door's host. It decides only whether the request is a
// crew's call to be passed on to a door, never what it may do there.
func peerNamespaceOf(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Aud json.RawMessage `json:"aud"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	var many []string
	if json.Unmarshal(claims.Aud, &many) != nil {
		var one string
		if json.Unmarshal(claims.Aud, &one) != nil {
			return ""
		}
		many = []string{one}
	}
	for _, aud := range many {
		if ns, ok := strings.CutPrefix(aud, peerAudiencePrefix); ok && len(validation.IsDNS1123Label(ns)) == 0 {
			return ns
		}
	}
	return ""
}

// asPeerCaller carries a crew's token for the namespace its audience names, as an anonymous caller that may reach
// ask_crew only.
func asPeerCaller(r *http.Request, token, namespace string) *http.Request {
	ctx := identity.WithCaller(r.Context(), identity.AnonymousCaller())
	ctx = withCredential(ctx, token)
	return r.WithContext(context.WithValue(ctx, peerAudienceKey{}, namespace))
}

// peerNamespaceFrom is the namespace of a crew's call, or "" for any other caller.
func peerNamespaceFrom(ctx context.Context) string {
	ns, _ := ctx.Value(peerAudienceKey{}).(string)
	return ns
}

// toolAskCrew and toolRequestHelp are the two tools a crew's agents may call.
const (
	toolAskCrew     = "ask_crew"
	toolRequestHelp = "request_help"
)

// crewMayCall is whether a tools/call names a tool a crew's agents may use.
func crewMayCall(req mcp.Request) bool {
	call, ok := req.(*mcp.CallToolRequest)
	if !ok || call.Params == nil {
		return false
	}
	return call.Params.Name == toolAskCrew || call.Params.Name == toolRequestHelp
}

// onlyAskCrewForCrews is the middleware that lets a crew's call reach ask_crew and request_help: every other
// tools/call from such a caller is refused before it runs.
func onlyAskCrewForCrews(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == "tools/call" && peerNamespaceFrom(ctx) != "" {
			if !crewMayCall(req) {
				return toolError("a crew's call may use ask_crew and request_help only"), nil
			}
		}
		return next(ctx, method, req)
	}
}
