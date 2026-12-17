package liaison

import (
	"os"

	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"
)

// The words the door says to the model of the client that calls it live in a prompt file the
// chart ships (prompts/liaison/liaison-tools.md) and the binary reads from the directory named by
// PromptsDirEnv. The binary holds no such text: a file or a section that is missing stops it at
// start (see Service.PromptsError), and it never answers with a default.
const (
	// PromptsDirEnv names the directory of the prompt files.
	PromptsDirEnv = "LIAISON_PROMPTS_DIR"
	// DefaultPromptsDir is where the chart mounts them.
	DefaultPromptsDir = "/etc/kubemoot/prompts"
	toolsFile         = "liaison-tools.md"
)

// Words are the descriptions of the tools and the hints their results carry.
type Words struct {
	ListCrews, Ask, AskCrew, RequestHelp, GetAnswer   string
	ListConversations, ExportConversation, MyAccounts string
	HintPending, HintPeerAccepted, HintPeerRefused    string
}

// LoadWords reads every section of the tools file from dir; the first one missing is the error.
func LoadWords(dir promptfiles.Dir) (Words, error) {
	var w Words
	for section, into := range map[string]*string{
		"list-crews": &w.ListCrews, "ask": &w.Ask, "ask-crew": &w.AskCrew, "request-help": &w.RequestHelp,
		"get-answer": &w.GetAnswer, "list-conversations": &w.ListConversations,
		"export-conversation": &w.ExportConversation, "my-accounts": &w.MyAccounts,
		"hint-pending": &w.HintPending, "hint-peer-accepted": &w.HintPeerAccepted, "hint-peer-refused": &w.HintPeerRefused,
	} {
		text, err := dir.Section(toolsFile, section)
		if err != nil {
			return Words{}, err
		}
		*into = text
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
