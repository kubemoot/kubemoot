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

package vectorstore

import "testing"

func TestAdministratorConnectionRequiresTLSUnlessTold(t *testing.T) {
	login := Login{Endpoint: Endpoint{Host: "pg", Port: 5432, Database: DefaultDatabase}, Username: "u", Password: "p@ss"}
	if got, want := login.url(), "postgres://u:p%40ss@pg:5432/"+DefaultDatabase+"?sslmode=require"; got != want {
		t.Errorf("url = %q, want %q", got, want)
	}
	login.SSLMode = "verify-full"
	if got, want := login.url(), "postgres://u:p%40ss@pg:5432/"+DefaultDatabase+"?sslmode=verify-full"; got != want {
		t.Errorf("url = %q, want %q", got, want)
	}
}
