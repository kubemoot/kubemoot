package bridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	headerContentType = "Content-Type"
	// stdinPipe and stdoutPipe name the two FIFOs in the pipe directory.
	stdinPipe  = "stdin"
	stdoutPipe = "stdout"
)

// generateSessionID creates a random session identifier for MCP SSE clients.
func generateSessionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Bridge creates named pipes (FIFOs) and bridges them to HTTP/SSE endpoints.
// It runs as a Kubernetes native sidecar alongside the MCP server container.
// The MCP server's stdin/stdout are redirected to the pipes via shell redirection.
//
// The bridge exposes three HTTP probes that gate Kubernetes lifecycle:
//
//   - /healthz       - bridge process alive AND pipes connected to MCP
//     (liveness probe target - restart on failure)
//   - /readyz        - MCP server has completed its initialize handshake
//     and is accepting tool calls (readiness probe target -
//     gates Service routing) + startupProbe target for the
//     long cold-start init window
//
// The init-handshake gate matters because stdio MCP servers (e.g. FastMCP)
// open their stdin/stdout pipes EARLY in startup - well before they've
// finished registering tools and processing the MCP `initialize` request.
// Without /readyz, the Kubernetes Service would route tool calls to a pod
// whose pipes are connected but whose MCP server is still initialising,
// producing `Failed to validate request: Received request before
// initialization was complete` errors. /readyz tracks the actual MCP
// initialize-request -> response cycle observed in the bridge.
type Bridge struct {
	pipeDir    string
	port       int
	healthPath string

	// True once the MCP server has connected to both pipes. Liveness signal.
	connected atomic.Bool

	// Times an MCP server process has opened the pipes. More than one means the
	// server restarted (or reopened its pipes) while SSE clients stayed connected.
	pipeSessions atomic.Int64

	// True after the bridge has observed a successful MCP `initialize`
	// response come back from the server. The flag resets on every pipe
	// disconnect (so a restarted MCP server appears un-ready until it
	// completes a fresh handshake). /readyz reads this; Kubernetes
	// readinessProbe + startupProbe target /readyz.
	initialized atomic.Bool

	// Outstanding `initialize` request IDs - populated when the bridge
	// observes an outgoing initialize request, consulted when a response
	// comes back so we can mark `initialized` only after the actual
	// MCP handshake completes (not on any random pass-through response).
	pendingInits sync.Map // string|float64 (JSON-RPC ID) -> struct{}

	// The result of the server's initialize handshake, kept so a client that connects later is
	// answered by the bridge: a stdio server takes one initialize per process, and the bridge
	// has already sent it. Cleared with initialized when the server process changes.
	initResult atomic.Pointer[json.RawMessage]

	// Sessions whose initialize went to the server because it arrived before the server's
	// handshake completed; their notifications/initialized is forwarded, not dropped.
	forwardedInits sync.Map // session id -> struct{}

	// Current stdin pipe writer (protected by pipeMu)
	pipeMu sync.Mutex
	stdin  io.WriteCloser

	// SSE clients by session id, and the routing of replies back to them
	clientMu sync.Mutex
	clients  map[string]chan []byte
	msgID    atomic.Int64
	router   *router

	// Largest reply, in bytes, the bridge will carry from the MCP server.
	maxReplyBytes int
}

// New creates a new Bridge instance.
func New(pipeDir string, port int, healthPath string) *Bridge {
	return &Bridge{
		pipeDir:    pipeDir,
		port:       port,
		healthPath: healthPath,
		clients:    make(map[string]chan []byte),
		router:     newRouter(),

		maxReplyBytes: maxReplyBytesFromEnv(),
	}
}

// Run copies the bridge binary to the pipe dir (for exec mode), creates FIFOs,
// starts the HTTP server, and loops reconnecting to pipes. Blocks until context is cancelled.
func (b *Bridge) Run(ctx context.Context) error {
	if err := b.installSelf(); err != nil {
		return err
	}
	if err := b.makePipes(); err != nil {
		return err
	}

	// Start HTTP server
	mux := http.NewServeMux()
	mux.HandleFunc("/sse", b.handleSSE)
	mux.HandleFunc("/message", b.handleMessage)
	mux.HandleFunc(b.healthPath, b.handleHealth)
	// /readyz: MCP server has completed its initialize handshake and is
	// accepting tool calls. Distinct from /healthz which only tracks
	// pipe connection - the MCP server can be connected but not yet
	// initialized for ~30-60s during cold start (FastMCP, etc.). The
	// kubemoot operator wires this as readinessProbe + startupProbe on
	// the bridge container of every MCPServer pod.
	mux.HandleFunc("/readyz", b.handleReady)

	server := &http.Server{
		Addr:    fmt.Sprintf(":%d", b.port),
		Handler: mux,
	}

	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()

	go func() {
		log.Printf("MCP bridge listening on :%d (health: %s, pipes: %s)", b.port, b.healthPath, b.pipeDir)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
		}
	}()

	// Main loop: connect to pipes, serve, reconnect on MCP server restart
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		log.Printf("Waiting for MCP server to connect to pipes...")
		if err := b.pipeSession(ctx); err != nil {
			log.Printf("Pipe session ended: %v", err)
		}
		b.connected.Store(false)
	}
}

// installSelf copies the bridge binary into the pipe dir so the main container can
// run it in exec mode, which removes the need for `sh` in the MCP server image.
func (b *Bridge) installSelf() error {
	selfPath, err := os.Executable()
	if err != nil {
		return nil
	}
	dst := filepath.Join(b.pipeDir, filepath.Base(selfPath))
	if err := installFile(selfPath, dst); err != nil {
		return fmt.Errorf("copy bridge binary to pipe dir: %w", err)
	}
	log.Printf("Copied bridge binary to %s", dst)
	return nil
}

// makePipes creates the stdin and stdout FIFOs with world read/write permissions,
// accepting ones left by a previous start of the sidecar.
func (b *Bridge) makePipes() error {
	for _, name := range []string{stdinPipe, stdoutPipe} {
		p := filepath.Join(b.pipeDir, name)
		if err := syscall.Mkfifo(p, 0666); err != nil && !os.IsExist(err) {
			return fmt.Errorf("mkfifo %s: %w", p, err)
		}
		if err := os.Chmod(p, 0666); err != nil {
			return fmt.Errorf("chmod %s: %w", p, err)
		}
	}
	return nil
}

// pipeSession opens the FIFOs (blocking until the MCP server connects),
// reads from stdout, and broadcasts to SSE clients. Returns on disconnect.
func (b *Bridge) pipeSession(ctx context.Context) error {
	stdinFile, stdoutFile, err := openPipes(ctx, filepath.Join(b.pipeDir, stdinPipe), filepath.Join(b.pipeDir, stdoutPipe))
	if err != nil {
		return err
	}

	defer func() { _ = stdoutFile.Close() }()
	defer func() { _ = stdinFile.Close() }()
	// Cancelling the context closes the pipe ends, which ends the blocked read below,
	// so the session does not wait for the MCP server to close its side.
	stopClosing := context.AfterFunc(ctx, func() {
		_ = stdoutFile.Close()
		_ = stdinFile.Close()
	})
	defer stopClosing()

	b.pipeMu.Lock()
	b.stdin = stdinFile
	b.pipeMu.Unlock()

	b.connected.Store(true)
	b.pipeSessions.Add(1)
	// Reset init state for the fresh MCP server process. The previous
	// initialization (if any, before a restart) belonged to the old
	// process; the new one needs its own handshake before /readyz
	// returns 200.
	b.resetHandshake()

	// Bridge-driven initialize handshake - closes the chicken-and-egg
	// deadlock with /readyz-based readiness probes. The first /readyz =>
	// 200 must happen BEFORE any external client connects, because
	// Kubernetes Services only route to ready pods and external clients
	// only connect through the Service. So the bridge itself acts as the
	// first MCP client: send `initialize` now, observe the response via
	// the readStdoutPipe loop (which calls maybeMarkInitialized to flip
	// the flag), then send the notifications/initialized notification to
	// complete the handshake per MCP protocol. A server takes one
	// initialize per process, so the bridge answers the initialize of
	// every client that connects later from this handshake's result
	// (answerHandshake) instead of passing a second one to the server.
	go b.sendBridgeInitialize()
	log.Printf("MCP server connected via pipes; bridge initiating MCP handshake")

	// Read JSON-RPC messages from stdout pipe and broadcast to SSE clients.
	// A reply larger than maxReplyBytes is discarded while it streams in.
	err = b.readStdoutPipe(stdoutFile, b.maxReplyBytes)

	b.pipeMu.Lock()
	b.stdin = nil
	b.pipeMu.Unlock()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("MCP server disconnected (EOF)")
}

// pipeOpener is one FIFO open in progress: the open blocks until the MCP server opens its
// end, so it runs in its own goroutine and delivers its result on done.
type pipeOpener struct {
	path string
	flag int
	done chan openResult
}

// openResult is what one FIFO opener delivers.
type openResult struct {
	file *os.File
	err  error
}

func startOpener(path string, flag int) *pipeOpener {
	o := &pipeOpener{path: path, flag: flag, done: make(chan openResult, 1)}
	go func() {
		f, err := os.OpenFile(path, flag, 0)
		o.done <- openResult{f, err}
	}()
	return o
}

// unblockFlag is the open flag that gives a blocked opener the end it waits for: a
// read-only open of a FIFO waits for a writer and a write-only open waits for a reader.
func (o *pipeOpener) unblockFlag() int {
	if o.flag == os.O_RDONLY {
		return os.O_WRONLY
	}
	return os.O_RDONLY
}

// openPipes opens both FIFOs, blocking until the MCP server opens its ends, and returns
// the bridge's stdin (write) and stdout (read) ends. When ctx ends or an open fails, it
// closes what it already holds and releases the opener still blocked, so nothing is left
// behind.
func openPipes(ctx context.Context, stdinPath, stdoutPath string) (stdin, stdout *os.File, err error) {
	openers := map[string]*pipeOpener{
		stdoutPipe: startOpener(stdoutPath, os.O_RDONLY),
		stdinPipe:  startOpener(stdinPath, os.O_WRONLY),
	}
	files := map[string]*os.File{}
	for len(files) < 2 && err == nil {
		err = awaitOneOpener(ctx, openers, files)
	}
	if err != nil {
		for _, f := range files {
			_ = f.Close()
		}
		for _, o := range openers {
			abandonOpener(o)
		}
		return nil, nil, err
	}
	return files[stdinPipe], files[stdoutPipe], nil
}

// awaitOneOpener waits for one of the pending openers (those in openers and not yet in
// files) and moves its file into files. It returns the open error, or ctx's error.
func awaitOneOpener(ctx context.Context, openers map[string]*pipeOpener, files map[string]*os.File) error {
	stdoutDone, stdinDone := pendingDone(openers, files, stdoutPipe), pendingDone(openers, files, stdinPipe)
	var name string
	var r openResult
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r = <-stdoutDone:
		name = stdoutPipe
	case r = <-stdinDone:
		name = stdinPipe
	}
	delete(openers, name)
	if r.err != nil {
		return fmt.Errorf("open %s pipe: %w", name, r.err)
	}
	files[name] = r.file
	return nil
}

// pendingDone is the opener's result channel while it is pending; nil (which blocks
// forever in a select) once its file was taken.
func pendingDone(openers map[string]*pipeOpener, files map[string]*os.File, name string) <-chan openResult {
	if o, ok := openers[name]; ok && files[name] == nil {
		return o.done
	}
	return nil
}

// openerRetry is how often an abandoned opener is given the other end of its pipe again.
const openerRetry = 10 * time.Millisecond

// abandonOpener lets the session return while a FIFO opener is still blocked: a blocked
// open cannot be interrupted, so the other end of the pipe is opened without blocking
// (and closed at once) until the opener returns; the file it delivers, if any, is closed.
// On Linux a blocked read-only open already counts as a reader, so the write-only
// non-blocking open succeeds; before the opener has called open, that open fails with
// ENXIO and is repeated. Any other failure (the pipe is gone) ends the attempts, since
// then the opener's own open fails too.
func abandonOpener(o *pipeOpener) {
	go func() {
		for {
			if err := unblockOpen(o); err != nil && !errors.Is(err, syscall.ENXIO) {
				return
			}
			select {
			case r := <-o.done:
				if r.file != nil {
					_ = r.file.Close()
				}
				return
			case <-time.After(openerRetry):
			}
		}
	}()
}

// unblockOpen opens the end of the pipe the opener waits for, without blocking, and
// closes it at once.
func unblockOpen(o *pipeOpener) error {
	f, err := os.OpenFile(o.path, o.unblockFlag()|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

// deliver sends a message to one session, or to every session when session is
// empty. A reply whose session has disconnected is dropped.
func (b *Bridge) deliver(session string, data []byte) {
	b.clientMu.Lock()
	defer b.clientMu.Unlock()

	if session != "" {
		if ch, ok := b.clients[session]; ok {
			send(ch, data)
		}
		return
	}
	for _, ch := range b.clients {
		send(ch, data)
	}
}

func send(ch chan []byte, data []byte) {
	select {
	case ch <- data:
	default:
		log.Printf("Dropping message for slow SSE client")
	}
}

// handleSSE establishes an SSE connection and streams MCP server responses.
func (b *Bridge) handleSSE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set(headerContentType, "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	// The session is registered before its id is announced: a client posts as soon as it reads the
	// endpoint event, and a reply that finds no session is dropped.
	sessionID := generateSessionID()
	ch := make(chan []byte, 64)
	b.clientMu.Lock()
	b.clients[sessionID] = ch
	b.clientMu.Unlock()

	// Send endpoint event with session ID so MCP clients know where to POST messages
	_, _ = fmt.Fprintf(w, "event: endpoint\ndata: /message?sessionId=%s\n\n", sessionID)
	flusher.Flush()

	defer func() {
		b.clientMu.Lock()
		delete(b.clients, sessionID)
		b.clientMu.Unlock()
		b.router.forget(sessionID)
		b.forwardedInits.Delete(sessionID)
	}()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case data := <-ch:
			id := b.msgID.Add(1)
			_, _ = fmt.Fprintf(w, "id: %d\nevent: message\ndata: %s\n\n", id, data)
			flusher.Flush()
		}
	}
}

// handleMessage accepts JSON-RPC requests and writes them to the MCP server's stdin pipe.
func (b *Bridge) handleMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !b.connected.Load() {
		http.Error(w, "MCP server not connected", http.StatusServiceUnavailable)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}

	if !json.Valid(body) {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	// A batch cannot be routed back to one session, so its replies would reach
	// every session sharing this server. MCP clients send one message per POST.
	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		http.Error(w, "JSON-RPC batch requests are not supported", http.StatusBadRequest)
		return
	}

	// Give a request an id unique across sessions so its reply returns to this
	// session only; then track outgoing `initialize` requests (by that id) so
	// readStdoutPipe can match the response and flip `initialized`.
	session := r.URL.Query().Get("sessionId")
	if b.answerHandshake(session, body) {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	body = b.router.outbound(session, body)
	b.trackOutgoingInitialize(body)

	b.pipeMu.Lock()
	stdin := b.stdin
	b.pipeMu.Unlock()

	if stdin == nil {
		http.Error(w, "MCP server not connected", http.StatusServiceUnavailable)
		return
	}

	// Write JSON-RPC message to stdin pipe followed by newline
	if _, err := fmt.Fprintf(stdin, "%s\n", body); err != nil {
		http.Error(w, "Failed to write to MCP server", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

// handleHealth returns 200 if MCP server is connected, 503 otherwise.
// Liveness-style probe - bridge process is alive AND its stdio pipes are
// connected. Does NOT track initialize-handshake completion (use /readyz
// for that). Intended target for Kubernetes livenessProbe.
func (b *Bridge) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(headerContentType, "application/json")
	if b.connected.Load() {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"status":"ok"}`)
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"status":"waiting for MCP server"}`)
	}
}

// handleReady returns 200 only when the MCP server has completed its
// `initialize` handshake. Distinct from /healthz: a freshly-started
// FastMCP (or similar) opens its stdin/stdout pipes early but takes
// 30-60s of cold-start work before it can answer tool calls. During
// that window, /healthz returns 200 (pipes are connected) but /readyz
// returns 503 (no initialize response observed yet). Intended target
// for Kubernetes readinessProbe AND startupProbe - the former gates
// Service routing, the latter gives generous time for the initial
// handshake without tripping liveness.
func (b *Bridge) handleReady(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(headerContentType, "application/json")
	if b.connected.Load() && b.initialized.Load() {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"status":"ready"}`)
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	if !b.connected.Load() {
		_, _ = fmt.Fprint(w, `{"status":"waiting for MCP server"}`)
	} else {
		_, _ = fmt.Fprint(w, `{"status":"waiting for MCP initialize handshake"}`)
	}
}

// trackOutgoingInitialize records the JSON-RPC ID of an outgoing
// `initialize` request so the response can later be matched and
// `initialized` flipped. Best-effort - silently no-ops on parse
// failure or when the message isn't an initialize.
//
// JSON-RPC ID can be a string or number per spec; we store the raw
// JSON form ("\"id\"" or "1") as the key so matching is exact.
func (b *Bridge) trackOutgoingInitialize(body []byte) {
	var rpc struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		return
	}
	if rpc.Method != "initialize" || len(rpc.ID) == 0 {
		return
	}
	b.pendingInits.Store(string(rpc.ID), struct{}{})
}

// maybeMarkInitialized inspects an incoming JSON-RPC response from the
// MCP server; if its ID matches a tracked outgoing `initialize`
// request AND it carries a non-error result, the MCP server has
// completed its handshake and is ready to serve tool calls. Flips
// `initialized` to true. Idempotent - subsequent matches are no-ops.
//
// When the matched response was the bridge's own initialize (id
// {@link #bridgeInitID}), also sends the protocol-required
// `notifications/initialized` to complete the handshake. Real-client
// initializes won't trigger that follow-up - they send their own
// notifications/initialized as part of their MCP protocol flow.
func (b *Bridge) maybeMarkInitialized(line []byte) {
	if b.initialized.Load() {
		return
	}
	var rpc struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(line, &rpc); err != nil {
		return
	}
	if len(rpc.ID) == 0 || len(rpc.Result) == 0 || len(rpc.Error) != 0 {
		return
	}
	idStr := string(rpc.ID)
	if _, ok := b.pendingInits.LoadAndDelete(idStr); !ok {
		return
	}
	result := append(json.RawMessage(nil), rpc.Result...)
	b.initResult.Store(&result)
	b.initialized.Store(true)
	log.Printf("MCP server initialize handshake complete - /readyz now returns 200")
	// Complete the protocol handshake when the response was OURS.
	// Real clients send their own notifications/initialized via the SSE
	// handler; only the bridge's own initialize needs this follow-up.
	if idStr == "\""+bridgeInitID+"\"" {
		go b.sendBridgeInitializedNotification()
	}
}

// resetHandshake forgets the handshake of the previous server process: a new process needs its
// own before /readyz returns 200, and its result is the one later clients are answered with.
func (b *Bridge) resetHandshake() {
	b.initialized.Store(false)
	b.initResult.Store(nil)
	b.forwardedInits.Clear()
	b.pendingInits.Range(func(k, _ any) bool {
		b.pendingInits.Delete(k)
		return true
	})
}

// answerHandshake answers a session's part of the MCP handshake once the server has completed
// its own: an initialize gets the server's initialize result under the client's id, and the
// client's notifications/initialized is dropped. Both would reach a server that has already
// been initialized, and a server that takes one initialize per process refuses the second.
// A session whose own initialize went to the server (it arrived before the server's handshake
// completed) has its notifications/initialized forwarded, since that handshake may be the one
// the server accepted. Without a subscribed session to answer, or before the server's handshake
// completes, it does nothing and the message goes to the server as before. It reports whether
// it handled the message.
func (b *Bridge) answerHandshake(session string, body []byte) bool {
	if session == "" || !b.subscribed(session) {
		return false
	}
	var rpc struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
	}
	if json.Unmarshal(body, &rpc) != nil {
		return false
	}
	result := b.initResult.Load()
	switch rpc.Method {
	case "initialize":
		if result == nil {
			b.forwardedInits.Store(session, struct{}{})
			return false
		}
		return b.answerInitialize(session, rpc.ID, *result)
	case "notifications/initialized":
		if _, forwarded := b.forwardedInits.LoadAndDelete(session); forwarded {
			return false
		}
		return result != nil
	default:
		return false
	}
}

// answerInitialize sends the session the server's initialize result under the client's id.
func (b *Bridge) answerInitialize(session string, id, result json.RawMessage) bool {
	if len(id) == 0 || string(id) == "null" {
		return false
	}
	reply, err := json.Marshal(map[string]json.RawMessage{
		"jsonrpc": json.RawMessage(`"2.0"`), "id": id, "result": result,
	})
	if err != nil {
		return false
	}
	b.deliver(session, reply)
	return true
}

// subscribed reports whether a session has an open SSE stream to answer on.
func (b *Bridge) subscribed(session string) bool {
	b.clientMu.Lock()
	defer b.clientMu.Unlock()
	_, ok := b.clients[session]
	return ok
}

// bridgeInitID is the JSON-RPC ID used for the bridge's own initialize
// request. Constant + recognizable so maybeMarkInitialized can tell
// bridge-initiated handshakes from real-client ones (only the
// bridge-initiated case needs the follow-up notifications/initialized).
const bridgeInitID = "kubemoot-bridge-init"

// sendBridgeInitialize writes the bridge's own MCP `initialize` JSON-RPC
// request to the MCP server's stdin pipe. Called when pipes connect so
// /readyz becomes reachable BEFORE any external client connects -
// breaking the chicken-and-egg deadlock that otherwise prevents
// readiness-probe-gated pods from ever entering Service rotation.
//
// Declares broad client capabilities so any subsequent real-client
// initialize is a no-op or refinement, not a new handshake the server
// must restart. Errors are logged but never fail the bridge - the
// handshake will simply not complete, /readyz will stay 503, and the
// Kubernetes liveness probe will eventually restart the pod via
// /healthz failure if the bridge can't write to the pipe at all.
func (b *Bridge) sendBridgeInitialize() {
	request := fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"initialize","params":`+
		`{"protocolVersion":"2024-11-05","capabilities":{"tools":{},"resources":{}},`+
		`"clientInfo":{"name":"kubemoot-mcp-bridge","version":"1.0"}}}`,
		bridgeInitID)
	b.pendingInits.Store("\""+bridgeInitID+"\"", struct{}{})
	b.pipeMu.Lock()
	stdin := b.stdin
	b.pipeMu.Unlock()
	if stdin == nil {
		log.Printf("Bridge initialize: stdin pipe not available (raced with disconnect)")
		return
	}
	if _, err := fmt.Fprintf(stdin, "%s\n", request); err != nil {
		log.Printf("Bridge initialize: failed to write to MCP stdin: %v", err)
		return
	}
	log.Printf("Bridge sent initialize request to MCP server; waiting for response")
}

// sendBridgeInitializedNotification writes the protocol-required
// `notifications/initialized` JSON-RPC notification after the server
// responds to the bridge's initialize request. Per MCP spec the client
// must send this to signal it's ready to send tool calls. Idempotent
// from the server's perspective; real clients will send their own
// notifications/initialized if they re-handshake.
func (b *Bridge) sendBridgeInitializedNotification() {
	const notification = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	b.pipeMu.Lock()
	stdin := b.stdin
	b.pipeMu.Unlock()
	if stdin == nil {
		return
	}
	if _, err := fmt.Fprintf(stdin, "%s\n", notification); err != nil {
		log.Printf("Bridge initialize: failed to send notifications/initialized: %v", err)
		return
	}
	log.Printf("Bridge handshake complete (sent notifications/initialized)")
	b.announceRestart()
}

// toolsListChanged is the MCP notification that tells a client to list tools again.
const toolsListChanged = `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`

// announceRestart sends notifications/tools/list_changed to every SSE client once
// a restarted MCP server has completed its handshake. SSE clients outlive a server
// process restart inside the pod, and the new process may offer other tools, so
// the clients list them again instead of keeping the previous process's list.
// The first server process needs no announcement: clients list tools after they
// connect.
func (b *Bridge) announceRestart() {
	if b.pipeSessions.Load() < 2 {
		return
	}
	log.Printf("MCP server restarted; sending notifications/tools/list_changed to SSE clients")
	b.deliver("", []byte(toolsListChanged))
}

// installFile puts a copy of src at dst by writing a temporary file in dst's
// directory and renaming it over dst. The rename replaces the directory entry,
// so it succeeds even while another process is executing the old dst: after a
// sidecar restart the main container is running the binary installed by the
// previous start, and writing into that file in place fails with ETXTBSY.
func installFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op once the rename has succeeded

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
