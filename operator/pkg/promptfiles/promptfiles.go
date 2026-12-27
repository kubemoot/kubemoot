/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package promptfiles reads the words a Go component says to a model from prompt files, as the
// agent runtime does in Java (PromptFiles): a file is plain text with ${name} placeholders, and a
// file with several texts marks each with a line "<!-- section: name -->". The component holds no
// instruction text of its own: a file that is missing, or a section a file lacks, is an error,
// never a default. A file may start with the frontmatter the chart ships it with; it is removed.
package promptfiles

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	placeholder = regexp.MustCompile(`\$\{([A-Za-z][A-Za-z0-9_.]*)\}`)
	sectionLine = regexp.MustCompile(`(?m)^<!-- section: ([A-Za-z0-9._-]+) -->[ \t]*$`)
)

// Dir is a directory of prompt files.
type Dir struct {
	path string
}

// New reads files from path.
func New(path string) Dir { return Dir{path: path} }

// Text is the text of a file, with its frontmatter and the blank lines at both ends removed.
func (d Dir) Text(file string) (string, error) {
	b, err := os.ReadFile(filepath.Join(d.path, filepath.Base(file)))
	if err != nil {
		return "", fmt.Errorf("prompt file %s cannot be read from %s: %w", file, d.path, err)
	}
	return strings.TrimSpace(withoutFrontmatter(string(b))), nil
}

// Section is one section of a file, with the blank lines at both ends removed.
func (d Dir) Section(file, name string) (string, error) {
	text, err := d.Text(file)
	if err != nil {
		return "", err
	}
	sections := sections(text)
	found, ok := sections[name]
	if !ok {
		return "", fmt.Errorf("prompt file %s has no section %q", file, name)
	}
	return found, nil
}

// Render is a section of a file with each ${name} the values hold replaced; a name the values
// lack stays as written.
func (d Dir) Render(file, name string, values map[string]string) (string, error) {
	text, err := d.Section(file, name)
	if err != nil {
		return "", err
	}
	return Fill(text, values), nil
}

// Fill replaces each ${name} the values hold, in one pass: a value is never searched again.
func Fill(template string, values map[string]string) string {
	return placeholder.ReplaceAllStringFunc(template, func(m string) string {
		if v, ok := values[placeholder.FindStringSubmatch(m)[1]]; ok {
			return v
		}
		return m
	})
}

func withoutFrontmatter(text string) string {
	if !strings.HasPrefix(text, "---\n") {
		return text
	}
	if _, rest, ok := strings.Cut(text[len("---\n"):], "\n---\n"); ok {
		return rest
	}
	return text
}

// SectionNames are the names of the sections a prompt file's text marks, sorted; none for a
// file that holds one text.
func SectionNames(text string) []string {
	return slices.Sorted(maps.Keys(sections(text)))
}

func sections(text string) map[string]string {
	found := map[string]string{}
	marks := sectionLine.FindAllStringSubmatchIndex(text, -1)
	for i, m := range marks {
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		found[text[m[2]:m[3]]] = strings.TrimSpace(text[m[1]:end])
	}
	return found
}
