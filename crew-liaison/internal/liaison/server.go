package liaison

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// Version is stamped by the build; the MCP handshake reports it.
var Version = "dev"

// DefaultDisplayName is the door's title when the install sets none.
const DefaultDisplayName = "Kubemoot"

// NewMCPServer registers the tools on a fresh MCP server: six always, and my_accounts when
// the install keeps connected accounts.
func NewMCPServer(svc *Service) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name: "kubemoot-crew-liaison", Title: svc.displayName(), Version: Version,
	}, nil)
	server.AddReceivingMiddleware(onlyAskCrewForCrews)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_crews",
		Description: svc.words.ListCrews,
	}, svc.ListCrews)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "ask",
		Description: svc.words.Ask,
		InputSchema: askInputSchema(),
	}, svc.Ask)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "ask_crew",
		Description: svc.words.AskCrew,
	}, svc.AskCrew)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "request_help",
		Description: svc.words.RequestHelp,
	}, svc.RequestHelp)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_answer",
		Description: svc.words.GetAnswer,
		InputSchema: getAnswerInputSchema(),
	}, svc.GetAnswer)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_conversations",
		Description: svc.words.ListConversations,
	}, svc.ListConversations)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "export_conversation",
		Description: svc.words.ExportConversation,
		InputSchema: exportInputSchema(),
	}, svc.ExportConversation)
	if svc.accounts != nil {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "my_accounts",
			Description: svc.words.MyAccounts,
			InputSchema: myAccountsSchema(),
		}, svc.MyAccounts)
	}
	return server
}

// NewHandler serves MCP at /mcp (bearer-protected when token is set) plus health probes.
func NewHandler(svc *Service, token string) http.Handler {
	return NewHandlerWithAuth(svc, token, nil)
}

// NewHandlerWithAuth is NewHandler with an authenticator that verifies callers' Kubernetes
// tokens. A nil or non-enforcing authenticator leaves the door as NewHandler makes it.
func NewHandlerWithAuth(svc *Service, token string, auth *identity.Authenticator) http.Handler {
	return NewHandlerWithFront(svc, token, auth, nil)
}

// SignInFront is a sign-in front mounted beside the door: its routes, and the address of
// the protected-resource metadata that a 401 on /mcp points the app to.
type SignInFront struct {
	Handler             http.Handler
	ResourceMetadataURL string
	// Verifier checks the door's own access tokens on /mcp; nil for a front that issues none.
	Verifier identity.Verifier
	// Links makes the connect links of connected accounts; nil when the door keeps none.
	Links LinkMaker
	// AccountsURL is the page where a person connects and disconnects their accounts.
	AccountsURL string
	// Sealer seals the state of an elicitation the client echoes back; nil sends the connect
	// link in the result to every client.
	Sealer StateSealer
	// Hop signs the assertion of a person for a crew's gateway; nil sends none.
	Hop *identity.HopSigner
}

// NewHandlerWithFront is NewHandlerWithAuth with a sign-in front (nil for none). The front
// answers the metadata documents and the /oauth routes; the door's 401 names its metadata.
func NewHandlerWithFront(svc *Service, token string, auth *identity.Authenticator, front *SignInFront) http.Handler {
	metadataURL := ""
	if front != nil {
		metadataURL = front.ResourceMetadataURL
	}
	server := NewMCPServer(svc)
	mcpHandler := newMCPHandler(server)
	mux := http.NewServeMux()
	gated := requireCaller(token, auth, metadataURL, mcpHandler)
	if front != nil && front.Verifier != nil {
		gated = requireDoor(front, token != "" || (auth != nil && auth.Enforcing()), mcpHandler, gated)
	}
	mux.Handle("/mcp", gated)
	if front != nil {
		mux.Handle("/.well-known/", front.Handler)
		mux.Handle("/oauth/", front.Handler)
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, "ok") })
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if !svc.isReady() {
			writeJSON(w, http.StatusServiceUnavailable, "not ready: the state connection is down")
			return
		}
		writeJSON(w, http.StatusOK, "ready")
	})
	return mux
}

// newMCPHandler serves server over Streamable HTTP, stateless with JSON responses: no session
// outlives a request, so a client's capabilities are known only when the request carries them.
func newMCPHandler(server *mcp.Server) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

// requireBearer gates next behind a static bearer token; an empty token disables the gate
// (for installs that authenticate at the edge, for example a Cloudflare Access front door).
func requireBearer(token, metadataURL string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(strings.TrimSpace(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			w.Header().Set("WWW-Authenticate", withMetadata(`Bearer realm="kubemoot-crew-liaison"`, metadataURL))
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
}
