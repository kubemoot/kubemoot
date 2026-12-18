package modeldoor

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/placement"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

func TestAnUnknownFootprintIsLoggedAtWarnWithTheRouteAndStatus(t *testing.T) {
	var out bytes.Buffer
	up := httptest.NewServer(jsonUpstream(new(map[string]any)))
	t.Cleanup(up.Close)
	placer := &fakePlacer{endpoint: up.URL, err: &placement.ErrNoFit{Kind: placement.KindUnknownFootprint, Reason: "no size"}}
	door := httptest.NewServer(New(Config{Crew: "c", Agent: "a", Phase: "EVALUATING",
		Aliases: map[string][]string{aliasDefault: {"m"}},
		Log:     slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn}))},
		placer, turn.NewRegistry(), nil))
	t.Cleanup(door.Close)

	resp := post(t, door.URL, "k", `{"model":"default"}`)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for _, want := range []string{"level=WARN", "route=/placement/v1/place", "status=409", "no size"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the log %q lacks %q", out.String(), want)
		}
	}
}

func TestThePromptSizeSentIsTheCharactersOfTheMessagesNotTheBytes(t *testing.T) {
	door, placer, _ := newDoor(t, jsonUpstream(new(map[string]any)), nil)
	// 5 + 4 + 3 characters, more bytes; the second message is a list of parts
	body := `{"model":"default","messages":[{"role":"user","content":"hello"},` +
		`{"role":"user","content":[{"type":"text","text":"é日本語"},{"type":"image_url"}]},` +
		`{"role":"user","content":"日本語"}]}`
	resp := post(t, door.URL, "k", body)
	_ = resp.Body.Close()

	placer.mu.Lock()
	defer placer.mu.Unlock()
	if len(placer.asked) != 1 || placer.asked[0].PromptChars != 12 {
		t.Fatalf("asked %+v; the characters of the message content are 12", placer.asked)
	}
}
