/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package generalquestions holds the fitness scenarios Kubemoot ships for every crew:
// general questions, which a crew answers at any turn without its specialists. A tiered
// suite runs them beside the crew's own scenarios, so no crew copies them.
package generalquestions

import (
	"embed"
	"io/fs"
)

//go:embed *.adl
var files embed.FS

// Scenarios returns the shipped scenarios, keyed as a crew's scenario ConfigMap keys
// its own: <name>.adl. Each call returns a new map.
func Scenarios() map[string]string {
	return read(files)
}

// read maps each scenario at the root of fsys to its content. The files are compiled
// in, so a read that fails is a broken build and panics.
func read(fsys fs.FS) map[string]string {
	names, err := fs.Glob(fsys, "*.adl")
	if err != nil {
		panic(err)
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			panic(err)
		}
		out[name] = string(content)
	}
	return out
}
