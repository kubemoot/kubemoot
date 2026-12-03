// Command qs-conformance-fixture loads the conformance corpus into a PostgreSQL with pgvector and serves
// the deterministic embeddings the corpus was made with, so a running retrieval engine can be held to the
// retrieval contract (conformance.TestEndpoint). It is the same table the Java indexer writes
// (data_<collection>: id, content, metadata, embedding) and an OpenAI-compatible /v1/embeddings.
//
//	qs-conformance-fixture -database postgres://... -collection conformance -listen 127.0.0.1:9100
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kubemoot/kubemoot/query-service-go/conformance"
)

func main() {
	database := flag.String("database", os.Getenv("KUBEMOOT_TEST_DATABASE_URL"),
		"PostgreSQL URL of an administrator, with the pgvector extension available")
	collection := flag.String("collection", "conformance", "the collection to load; its table is data_<collection>")
	listen := flag.String("listen", "127.0.0.1:9100", "where to serve /v1/embeddings")
	flag.Parse()
	if *database == "" {
		log.Fatal("-database or KUBEMOOT_TEST_DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	if err := load(ctx, *database, *collection); err != nil {
		log.Fatal(err)
	}
	cancel()
	log.Printf("loaded %d passages into data_%s", len(conformance.Corpus), *collection)
	http.HandleFunc("/v1/embeddings", embeddings)
	log.Fatal(http.ListenAndServe(*listen, nil))
}

// load makes the table and fills it with the corpus, replacing what it held.
func load(ctx context.Context, url, collection string) error {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	table := pgx.Identifier{"data_" + collection}.Sanitize()
	stmts := []string{
		"CREATE EXTENSION IF NOT EXISTS vector",
		"DROP TABLE IF EXISTS " + table,
		fmt.Sprintf("CREATE TABLE %s (id uuid DEFAULT gen_random_uuid() PRIMARY KEY, content text, "+
			"metadata json, embedding vector(%d))", table, conformance.Dimensions),
	}
	for _, s := range stmts {
		if _, err := conn.Exec(ctx, s); err != nil {
			return err
		}
	}
	for _, p := range conformance.Corpus {
		md := map[string]any{"file_path": p.Path}
		if p.Link != "" {
			md["repo_url"], md["ref"], md["repo_path"] = p.Link, "main", p.Path
		}
		raw, _ := json.Marshal(md)
		if _, err := conn.Exec(ctx, "INSERT INTO "+table+" (content, metadata, embedding) VALUES ($1, $2::json, $3::vector)",
			p.Text, string(raw), vectorLiteral(conformance.Embed(p.Text))); err != nil {
			return err
		}
	}
	return nil
}

func vectorLiteral(v []float64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = fmt.Sprint(x)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// embeddings answers the OpenAI-compatible embeddings request with the deterministic embedding.
func embeddings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input any `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	input := ""
	switch v := req.Input.(type) {
	case string:
		input = v
	case []any:
		if len(v) > 0 {
			input, _ = v[0].(string)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"embedding": conformance.Embed(input)}}})
}
