/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package gateway

import (
	"encoding/json"
	"slices"
	"sort"
)

// CallerList is the file the Kubemoot gateway reads: for each caller's subject, the tools it may use
// and the discussion folders it may name. An account it does not hold is not a caller.
type CallerList struct {
	Callers map[string][]CallerTool `json:"callers"`
	Folders map[string][]string     `json:"folders,omitempty"`
	// MetaTools lists, for a caller that does not have every one, the Backend's own tools it may use.
	MetaTools map[string][]string `json:"metaTools,omitempty"`
}

// CallerTool is one tool of one server a caller may use.
type CallerTool struct {
	Server string `json:"server"`
	Tool   string `json:"tool"`
}

// CallerListJSON writes the list of callers and their tools from the same input as the product's rules,
// so the two cannot disagree.
func CallerListJSON(in Input) ([]byte, error) {
	list := CallerList{Callers: map[string][]CallerTool{}, Folders: map[string][]string{},
		MetaTools: map[string][]string{}}
	for _, c := range in.Callers {
		allowed := Allowed(in.Servers, c)
		tools := make([]CallerTool, 0, len(allowed))
		for _, ref := range allowed {
			tools = append(tools, CallerTool(ref))
		}
		sort.Slice(tools, func(i, j int) bool {
			return tools[i].Server+"/"+tools[i].Tool < tools[j].Server+"/"+tools[j].Tool
		})
		list.Callers[c.Subject()] = tools
		if len(c.Folders) > 0 {
			// Sorted, because the operator compares the digest of these bytes with the one the
			// gateway holds, and the folders arrive in the order a cached list happened to give.
			folders := slices.Clone(c.Folders)
			slices.Sort(folders)
			list.Folders[c.Subject()] = folders
		}
		if c.MetaTools != nil {
			list.MetaTools[c.Subject()] = c.MetaTools
		}
	}
	return json.Marshal(list)
}
