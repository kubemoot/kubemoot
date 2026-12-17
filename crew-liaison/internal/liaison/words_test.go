package liaison

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"
)

// The words of the hints as the door said them before they moved to the
// prompt file: the model of a client must receive the same bytes.
const (
	wantHintPending      = "The crew is still deliberating; discussions take one to several minutes. Call get_answer with this ticket; each call waits up to 45 seconds and returns the answer as soon as it exists. Keep calling until status is \"answered\" or \"failed\". Do not ask again; if you must, pass this ticket in ask's ticket argument to rejoin it."
	wantHintPeerAccepted = "The call is made. The answer arrives as a peer_answer message in your thread: weigh it as evidence from another crew, and say what you could not verify."
	wantHintPeerRefused  = "The call was not made. Answer with what you have, and say what the other crew could not add."
)

func TestTheFileHoldsTheHintsTheDoorSaidBefore(t *testing.T) {
	w, err := LoadWords(promptsDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]string{
		"hint-pending":       {w.HintPending, wantHintPending},
		"hint-peer-accepted": {w.HintPeerAccepted, wantHintPeerAccepted},
		"hint-peer-refused":  {w.HintPeerRefused, wantHintPeerRefused},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s: %q, want %q", name, pair[0], pair[1])
		}
	}
}

func TestWordsWithoutTheirFileOrSectionAreAnErrorNeverADefault(t *testing.T) {
	if _, err := LoadWords(promptfiles.New(t.TempDir())); err == nil || !strings.Contains(err.Error(), hintsFile) {
		t.Fatalf("a missing file must name itself: %v", err)
	}
	t.Setenv(PromptsDirEnv, t.TempDir())
	svc := NewService(nil, nil, nil, 1)
	if svc.PromptsError() == nil {
		t.Fatal("a service without its prompt files must report it, so the door stops at start")
	}
}

func TestTheSectionReportedMissingIsAlwaysTheFirstOneInReadingOrder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, hintsFile), []byte("<!-- section: hint-peer-accepted -->\nx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		_, err := LoadWords(promptfiles.New(dir))
		if err == nil || !strings.Contains(err.Error(), `"hint-pending"`) {
			t.Fatalf("the first section in reading order is the one reported: %v", err)
		}
	}
}
