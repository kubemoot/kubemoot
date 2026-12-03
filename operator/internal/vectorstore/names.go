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

// Package vectorstore is the operator's side of the installation's vector store, one
// PostgreSQL with the pgvector extension. It names a namespace's schema and role and a
// RAGSource's collection, reads the endpoint the installation setting gives, and
// provisions the schema and role as the administrator.
package vectorstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	// maxIdentifier is PostgreSQL's identifier limit in bytes.
	maxIdentifier = 63
	// schemaPrefix starts every schema and role the operator makes, so they are easy
	// to tell from the administrator's own.
	schemaPrefix = "kubemoot_"
	// tablePrefix is the prefix of a collection's table; the indexer and the query
	// service both add it.
	tablePrefix = "data_"
	// rebuildSuffixLength is the room a rebuild's collection name needs for its hash
	// and time: "_" + 6 hex + "_" + a base-36 timestamp.
	rebuildSuffixLength = 16
	// hashLength is the length of the hash that keeps a shortened name unique.
	hashLength = 8
)

// SchemaName is the schema, and the role that owns it, of a namespace. A namespace name
// holds no underscore, so replacing its hyphens keeps two namespaces apart. A name too long
// for PostgreSQL is cut and ends in a hash of the whole name.
func SchemaName(namespace string) string {
	return fit(schemaPrefix+identifier(namespace), namespace, maxIdentifier)
}

// CollectionName is the collection the operator gives a RAGSource: its name as a
// PostgreSQL identifier. It leaves room for the table prefix and the suffix a rebuild adds.
func CollectionName(ragSource string) string {
	return fit(identifier(ragSource), ragSource, maxIdentifier-len(tablePrefix)-rebuildSuffixLength)
}

// identifier maps a Kubernetes name onto the characters an unquoted PostgreSQL
// identifier takes.
func identifier(name string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '.' {
			return '_'
		}
		return r
	}, name)
}

// fit returns id when it fits limit, else its start and a hash of key.
func fit(id, key string, limit int) string {
	if len(id) <= limit {
		return id
	}
	sum := sha256.Sum256([]byte(key))
	suffix := "_" + hex.EncodeToString(sum[:])[:hashLength]
	return id[:limit-len(suffix)] + suffix
}

// Table is the table a collection is stored in.
func Table(collection string) string { return tablePrefix + collection }

// Endpoint is where the PostgreSQL server is.
type Endpoint struct {
	Host     string
	Port     int
	Database string
}

// Defaults of an endpoint that leaves them out.
const (
	DefaultPort     = 5432
	DefaultDatabase = "vectors"
)

// ParseEndpoint reads host[:port][/database]. Credentials in it are refused: they
// belong in the Secrets, never in a setting that crews and logs can see.
func ParseEndpoint(raw string) (Endpoint, error) {
	if strings.Contains(raw, "@") || strings.Contains(raw, "://") {
		return Endpoint{}, fmt.Errorf("vector store endpoint %q must be host[:port][/database], with no scheme or credentials", raw)
	}
	hostPort, db, _ := strings.Cut(raw, "/")
	host, portText, hasPort := strings.Cut(hostPort, ":")
	if host == "" {
		return Endpoint{}, fmt.Errorf("vector store endpoint %q has no host", raw)
	}
	ep := Endpoint{Host: host, Port: DefaultPort, Database: DefaultDatabase}
	if db != "" {
		ep.Database = db
	}
	if hasPort {
		port, err := parsePort(portText)
		if err != nil {
			return Endpoint{}, fmt.Errorf("vector store endpoint %q: %w", raw, err)
		}
		ep.Port = port
	}
	return ep, nil
}

func parsePort(text string) (int, error) {
	port, err := strconv.Atoi(text)
	if err != nil || strconv.Itoa(port) != text || port < 1 || port > 65535 {
		return 0, fmt.Errorf("port %q is not a number from 1 to 65535", text)
	}
	return port, nil
}

// String is the endpoint in the form ParseEndpoint reads.
func (e Endpoint) String() string { return fmt.Sprintf("%s:%d/%s", e.Host, e.Port, e.Database) }
