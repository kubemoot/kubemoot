package split

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

// overhead is the time a call may take beyond the program's own: copying and clearing. A safety net.
const overhead = time.Minute

const unreachable = "the program was not run: the sandbox's program runner at %s could not be reached: %w"

// Client sends calls to the runner container. It implements runner.Remote.
type Client struct {
	addr string
	key  string
	turn *gate
	http *http.Client
	// seenAt is where the runner puts a view of the server's directory: the same path. Tests, whose two
	// sides share one filesystem, set it.
	seenAt func(path string) string
}

// NewClient calls the runner at addr ("127.0.0.1:port") with the pod's channel key.
func NewClient(addr, key string) *Client {
	// No proxy: the call never leaves the pod.
	return &Client{addr: addr, key: key, turn: newGate(), http: &http.Client{Transport: &http.Transport{}},
		seenAt: func(path string) string { return path }}
}

// stopWait bounds the call that stops the runner: a safety net, the runner answers at once.
const stopWait = 5 * time.Second

// scheme is how the runner is reached: the two containers share the pod's loopback.
const scheme = "http://"

// Stop refuses the calls that wait and every later one, and tells the runner to end the program that
// runs, clear up and exit. It does not wait for the running call, which gets the runner's answer.
func (c *Client) Stop(ctx context.Context) error {
	c.turn.close()
	ctx, cancel := context.WithTimeout(ctx, stopWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, scheme+c.addr+stopPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set(authHeader, authScheme+c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("stop the program runner: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("stop the program runner: %s", resp.Status)
	}
	return nil
}

// Run sends one program to the runner and returns what it printed.
func (c *Client) Run(ctx context.Context, call runner.Call) (runner.Result, error) {
	leave, err := c.turn.enter(ctx, maxWait)
	if err != nil {
		return runner.Result{}, err
	}
	defer leave()
	ctx, cancel := context.WithTimeout(ctx, call.Timeout+overhead)
	defer cancel()
	body, written := c.stream(call)
	defer func() { _ = body.Close() }()
	res, err := c.post(ctx, body)
	_ = body.Close() // the runner may answer without reading all of it; the writer then stops
	if werr := <-written; werr != nil && !errors.Is(werr, io.ErrClosedPipe) {
		return runner.Result{}, werr
	}
	return res, err
}

// stream is the call's tar as it is written, and the writer's error.
func (c *Client) stream(call runner.Call) (*io.PipeReader, <-chan error) {
	r, w := io.Pipe()
	written := make(chan error, 1)
	go func() {
		err := writeCall(w, call, c.seenAt)
		written <- err
		_ = w.CloseWithError(err)
	}()
	return r, written
}

func (c *Client) post(ctx context.Context, body io.Reader) (runner.Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, scheme+c.addr+runPath, io.NopCloser(body))
	if err != nil {
		return runner.Result{}, err
	}
	req.Header.Set(authHeader, authScheme+c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return runner.Result{}, fmt.Errorf(unreachable, c.addr, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return runner.Result{}, fmt.Errorf("the program was not run: the sandbox's program runner refused the call (%s)",
			resp.Status)
	}
	var out reply
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return runner.Result{}, fmt.Errorf("the program's result was lost: %w", err)
	}
	if out.Error != "" {
		return runner.Result{}, errors.New(out.Error)
	}
	return out.Result, nil
}

// Ready reports whether the runner answers.
func (c *Client) Ready(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+c.addr+healthPath, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}
