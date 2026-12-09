/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package claims

import "testing"

func TestEnabledOnlyForTheExactValueTheOperatorWrites(t *testing.T) {
	for value, want := range map[string]bool{
		"true": true, "": false, "false": false, "TRUE": false, "True": false, "1": false, "yes": false, " true": false,
	} {
		got := Enabled(func(name string) string {
			if name != EnvSourced {
				t.Fatalf("read %q, want %q", name, EnvSourced)
			}
			return value
		})
		if got != want {
			t.Errorf("value %q: Enabled = %v, want %v", value, got, want)
		}
	}
}
