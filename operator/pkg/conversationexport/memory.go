/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package conversationexport

import "sort"

// memoryPart is the memory part of one conversation. Memory is kept in the Moot store, which exports
// a scope at a time and names no conversation, so a conversation export lists no facts and says why.
type memoryPart struct {
	files   map[string][]byte
	part    Part
	leftOut []LeftOut
}

// memoryReason is what the manifest says about the memory part.
const memoryReason = "memory is kept in the Moot store and is exported by scope"

func memoryOf() memoryPart {
	return memoryPart{part: Part{Path: DirMemory + "/", Status: StatusNotKept, Reason: memoryReason}}
}

// writeMemory writes the OMPI files under memory/, in path order.
func writeMemory(put func(string, []byte) error, p *prepared) (Part, error) {
	names := make([]string, 0, len(p.memory.files))
	for name := range p.memory.files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := put(DirMemory+"/"+name, p.memory.files[name]); err != nil {
			return p.memory.part, err
		}
	}
	return p.memory.part, nil
}
