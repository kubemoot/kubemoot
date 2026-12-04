/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAdminLoginReadsTheURL(t *testing.T) {
	l, err := adminLogin("postgres://postgres:pw@db.example:5433/vectors?sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	if l.Endpoint.Host != "db.example" || l.Endpoint.Port != 5433 || l.Endpoint.Database != "vectors" ||
		l.Username != "postgres" || l.Password != "pw" || l.SSLMode != "require" {
		t.Errorf("login = %+v", l)
	}
	l, _ = adminLogin("postgres://u:p@h:5432/d")
	if l.SSLMode != "disable" {
		t.Errorf("sslmode = %q, want disable when the URL names none", l.SSLMode)
	}
}

func TestAdminLoginRefusesWhatItCannotUse(t *testing.T) {
	for _, raw := range []string{"", "not a url", "postgres://u:p@h/d", "postgres://u:p@h:5432", "postgres://u:p@:5432/d"} {
		if _, err := adminLogin(raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}

func TestRunNeedsOneNamespaceAndADatabase(t *testing.T) {
	var out bytes.Buffer
	if err := run(nil, "postgres://u:p@h:5432/d", &out); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("err = %v, want usage", err)
	}
	if err := run([]string{"ns"}, "", &out); err == nil {
		t.Error("a missing database URL was accepted")
	}
	if out.Len() != 0 {
		t.Errorf("printed %q on failure", out.String())
	}
}

func TestPasswordsDiffer(t *testing.T) {
	a, _ := newPassword()
	b, _ := newPassword()
	if a == b || len(a) != 32 {
		t.Errorf("passwords %q %q", a, b)
	}
}
