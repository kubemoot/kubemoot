/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package toolentry parses an Agent's enabledTools and disabledTools entries. An entry is a tool
// name ("search") or the tool and its MCPServer ("server/search"). Every place in the operator that
// reads those lists uses Split, so a server-qualified entry is read one way everywhere.
package toolentry

import "strings"

// Separator joins the MCPServer and the tool in an entry.
const Separator = "/"

// Split separates an entry into its server and tool. The server is empty for a bare tool name, and
// for an entry that is not a server and a tool (a leading or trailing separator).
func Split(entry string) (server, tool string) {
	if i := strings.Index(entry, Separator); i > 0 && i < len(entry)-1 {
		return entry[:i], entry[i+1:]
	}
	return "", entry
}

// Tool is the tool name of an entry, whether or not it names a server.
func Tool(entry string) string {
	_, tool := Split(entry)
	return tool
}
