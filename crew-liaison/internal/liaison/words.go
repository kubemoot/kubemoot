package liaison

import (
	"os"

	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"
)

// The instructions the door returns in its results live in a prompt file the
// chart ships (prompts/liaison/liaison-hints.md) and the binary reads from the directory named by
// PromptsDirEnv. The binary holds no such text: a file or a section that is missing stops it at
// start (see Service.PromptsError), and it never answers with a default.
const (
	// PromptsDirEnv names the directory of the prompt files.
	PromptsDirEnv = "LIAISON_PROMPTS_DIR"
	// DefaultPromptsDir is where the chart mounts them.
	DefaultPromptsDir = "/etc/kubemoot/prompts"
	hintsFile         = "liaison-hints.md"
)

// Words are the instructions the results of the tools carry. The descriptions of the tools stay in
// the code: they are the tool's MCP contract, read by any client.
type Words struct {
	HintPending, HintPeerAccepted, HintPeerRefused string
}

// hintSections are the sections of the hints file, in the order they are read, so the section
// reported missing is always the first one in this list.
var hintSections = []string{"hint-pending", "hint-peer-accepted", "hint-peer-refused"}

// LoadWords reads every section of the hints file from dir; the first one missing is the error.
func LoadWords(dir promptfiles.Dir) (Words, error) {
	var w Words
	into := []*string{&w.HintPending, &w.HintPeerAccepted, &w.HintPeerRefused}
	for i, section := range hintSections {
		text, err := dir.Section(hintsFile, section)
		if err != nil {
			return Words{}, err
		}
		*into[i] = text
	}
	return w, nil
}

// promptsDir is the directory the prompt files are read from.
func promptsDir() promptfiles.Dir {
	if dir := os.Getenv(PromptsDirEnv); dir != "" {
		return promptfiles.New(dir)
	}
	return promptfiles.New(DefaultPromptsDir)
}

// PromptsError is why the prompt files could not be read, nil when they were.
func (s *Service) PromptsError() error { return s.wordsErr }
