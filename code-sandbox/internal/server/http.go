package server

import (
	"crypto/subtle"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Paths the HTTP transport serves. The gateway reaches the MCP endpoint at
// MCPPath; the health paths are for an MCPServer's healthPath and readinessPath.
const (
	MCPPath       = "/mcp"
	HealthPath    = "/healthz"
	ReadinessPath = "/readyz"
)

// HTTPHandler serves the MCP Streamable HTTP transport at MCPPath, and a plain
// 200 on the two health paths. All sessions share one MCP server, as the tools
// hold no per-session state.
func (s *Server) HTTPHandler() (http.Handler, error) {
	srv, err := s.MCP()
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle(MCPPath, s.guarded(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)))
	ok := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	}
	mux.HandleFunc(HealthPath, ok)
	mux.HandleFunc(ReadinessPath, func(w http.ResponseWriter, req *http.Request) {
		if s.Ready != nil {
			if err := s.Ready(req.Context()); err != nil {
				http.Error(w, "not ready: "+err.Error(), http.StatusServiceUnavailable)
				return
			}
		}
		ok(w, req)
	})
	return mux, nil
}

// bearer is the scheme of the Authorization header a caller presents CallerKey with.
const bearer = "Bearer "

// authorized reports whether req carries the caller key, or none is asked for.
func (s *Server) authorized(req *http.Request) bool {
	if s.CallerKey == "" {
		return true
	}
	given, ok := strings.CutPrefix(req.Header.Get("Authorization"), bearer)
	return ok && subtle.ConstantTimeCompare([]byte(given), []byte(s.CallerKey)) == 1
}

// guarded refuses the requests Refuse names, and those without the caller key.
func (s *Server) guarded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if s.Refuse != nil && s.Refuse(req.RemoteAddr) {
			http.Error(w, "calls from inside this pod are refused", http.StatusForbidden)
			return
		}
		if !s.authorized(req) {
			http.Error(w, "the call carries no valid caller key", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, req)
	})
}

// FromOwnAddress reports whether remoteAddr is an address of this pod: the loopback, a link-local address
// (which a service's way back to its own pod may use) or an address of one of its interfaces. An address
// that cannot be read counts as one.
func FromOwnAddress(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return true
	}
	own, err := net.InterfaceAddrs()
	if err != nil {
		return true
	}
	return slices.ContainsFunc(own, func(a net.Addr) bool {
		n, ok := a.(*net.IPNet)
		return ok && n.IP.Equal(ip)
	})
}
