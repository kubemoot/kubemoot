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

// Command vectorstore-provision gives a namespace its schema and role in a PostgreSQL, the way the
// operator does (vectorstore.PGAdmin.Ensure), and prints the login as the environment variables the
// indexer reads. CI uses it so the indexer's start-up test runs as a role the operator provisioned, not
// as one a test script made by hand.
//
// Usage: vectorstore-provision <namespace>
//
// The output holds the role's password. Write it to a file or an environment file that is not logged
// (CI appends it to GITHUB_ENV after masking the password), never to a log.
//
// The administrator's URL is in KUBEMOOT_TEST_DATABASE_URL, for example
// postgres://postgres:admin@127.0.0.1:5432/vectors?sslmode=disable.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"

	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

const databaseURLEnv = "KUBEMOOT_TEST_DATABASE_URL"

func main() {
	if err := run(os.Args[1:], os.Getenv(databaseURLEnv), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "vectorstore-provision:", err)
		os.Exit(1)
	}
}

func run(args []string, adminURL string, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: vectorstore-provision <namespace> (the output holds the role's password: do not log it)")
	}
	login, err := adminLogin(adminURL)
	if err != nil {
		return err
	}
	password, err := newPassword()
	if err != nil {
		return err
	}
	schema := vectorstore.SchemaName(args[0])
	tenant := vectorstore.Tenant{Schema: schema, Role: schema, Password: password, Fresh: true}
	if err := (vectorstore.PGAdmin{}).Ensure(context.Background(), login, tenant); err != nil {
		return err
	}
	for _, kv := range [][2]string{
		{"KUBEMOOT_VECTORSTORE_HOST", login.Endpoint.Host},
		{"KUBEMOOT_VECTORSTORE_PORT", strconv.Itoa(login.Endpoint.Port)},
		{"KUBEMOOT_VECTORSTORE_DATABASE", login.Endpoint.Database},
		{"KUBEMOOT_VECTORSTORE_SCHEMA", tenant.Schema},
		{"KUBEMOOT_VECTORSTORE_SSLMODE", login.SSLMode},
		{"KUBEMOOT_VECTORSTORE_USER", tenant.Role},
		{"KUBEMOOT_VECTORSTORE_PASSWORD", tenant.Password},
	} {
		if _, err := fmt.Fprintf(out, "%s=%s\n", kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

// adminLogin reads the administrator's login from a postgres:// URL.
func adminLogin(raw string) (vectorstore.Login, error) {
	if raw == "" {
		return vectorstore.Login{}, fmt.Errorf("%s is not set", databaseURLEnv)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || len(u.Path) < 2 {
		return vectorstore.Login{}, fmt.Errorf("%s must be postgres://user:password@host:port/database", databaseURLEnv)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return vectorstore.Login{}, fmt.Errorf("%s needs a port", databaseURLEnv)
	}
	pass, _ := u.User.Password()
	sslMode := u.Query().Get("sslmode")
	if sslMode == "" {
		sslMode = "disable"
	}
	return vectorstore.Login{
		Endpoint: vectorstore.Endpoint{Host: u.Hostname(), Port: port, Database: u.Path[1:]},
		Username: u.User.Username(), Password: pass, SSLMode: sslMode,
	}, nil
}

func newPassword() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
