/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package toolentry

import "testing"

const find = "find"

func TestSplit(t *testing.T) {
	cases := map[string][2]string{
		find:              {"", find},
		"srv/" + find:     {"srv", find},
		"srv/find/deeper": {"srv", "find/deeper"},
		"/find":           {"", "/find"},
		"srv/":            {"", "srv/"},
		"":                {"", ""},
	}
	for entry, want := range cases {
		if server, tool := Split(entry); server != want[0] || tool != want[1] {
			t.Errorf("Split(%q) = %q, %q, want %q, %q", entry, server, tool, want[0], want[1])
		}
	}
}

func TestToolDropsTheServer(t *testing.T) {
	if Tool("srv/"+find) != find || Tool(find) != find {
		t.Error("Tool must give the tool name of either form")
	}
}
