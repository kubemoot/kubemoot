package bus

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"
)

// Instructions assembles what a turn tells the harness to follow: the agent's system prompt, and the
// bodies of the skills the coordinator selected for the thread.
type Instructions struct {
	system    string
	skillsDir string
	prompts   promptfiles.Dir
}

// blocksFile holds the headings that introduce the skills; the agent runtime reads the same file.
const blocksFile = "context-blocks.md"

// LoadInstructions reads the system prompt file once. A missing file is an agent with no
// instructions, not an error: the policy ConfigMap is optional.
// The headings of the skills are the sections skills and skill-heading of context-blocks.md in prompts.
func LoadInstructions(prompts promptfiles.Dir, systemFile, skillsDir string) Instructions {
	var system string
	if systemFile != "" {
		if b, err := os.ReadFile(systemFile); err == nil {
			system = string(b)
		}
	}
	return Instructions{system: system, skillsDir: skillsDir, prompts: prompts}
}

// For returns the instructions for a turn that selected the named skills. A skill name that is
// malformed (a path separator) or whose file is missing is skipped. The headings that introduce the
// skills come from context-blocks.md: when that file or a section is missing and a skill is
// selected, the turn fails with the error, never with a default heading.
func (i Instructions) For(skills []string) (string, error) {
	body, err := i.skills(skills)
	switch {
	case err != nil:
		return "", err
	case i.system == "":
		return body, nil
	case body == "":
		return i.system, nil
	}
	return i.system + "\n\n" + body, nil
}

func (i Instructions) skills(names []string) (string, error) {
	var sb strings.Builder
	for _, name := range names {
		if name == "" || strings.ContainsAny(name, "/\\\x00") || i.skillsDir == "" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(i.skillsDir, name+".txt"))
		if err != nil {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		heading, err := i.prompts.Render(blocksFile, "skill-heading", map[string]string{"name": name})
		if err != nil {
			return "", err
		}
		sb.WriteString(heading + "\n" + string(b))
	}
	if sb.Len() == 0 {
		return "", nil
	}
	intro, err := i.prompts.Section(blocksFile, "skills")
	if err != nil {
		return "", err
	}
	return intro + "\n\n" + sb.String() + "\n", nil
}
