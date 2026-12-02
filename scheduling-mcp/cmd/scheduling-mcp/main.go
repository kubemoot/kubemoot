// Command scheduling-mcp is the stdio MCP server for kubemoot's
// scheduling primitives. It writes ScheduleRecords to the crew's own NATS KV bucket
// (kubemoot_scheduled_<crew>, made by the operator) that the operator's scheduler poller fires.
//
// Configuration via env vars:
//
//	NATS_URL       — NATS server (default nats://nats.nats.svc.cluster.local:4222)
//	NATS_CREDS_FILE, NATS_INBOX_PREFIX: the crew's scheduled user, set by the operator
//	KUBEMOOT_CREW       — the crew this MCP serves (required)
//	KUBEMOOT_NAMESPACE  — the crew's namespace; falls back to the
//	                      service-account namespace file (one is required)
//
// Reads JSON-RPC messages line-by-line on stdin, writes responses on
// stdout. See internal/server for the protocol, internal/handlers for
// the four tools (set_reminder, schedule_followup, list_scheduled,
// cancel_scheduled).
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/scheduling-mcp/internal/handlers"
	"github.com/kubemoot/kubemoot/scheduling-mcp/internal/natskv"
	"github.com/kubemoot/kubemoot/scheduling-mcp/internal/scope"
	"github.com/kubemoot/kubemoot/scheduling-mcp/internal/server"
	"github.com/kubemoot/kubemoot/scheduling-mcp/pkg/record"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "kubemoot-scheduling-mcp"
	serverVersion   = "0.1.0"
)

func main() {
	natsURL := getenv("NATS_URL", "nats://nats.nats.svc.cluster.local:4222")
	crew := os.Getenv("KUBEMOOT_CREW")
	if crew == "" {
		fmt.Fprintln(os.Stderr, "KUBEMOOT_CREW is required")
		os.Exit(2)
	}
	namespace, err := scope.NamespaceFromEnvironment()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	// Log to stderr; stdout is reserved for the MCP wire protocol.
	log.SetOutput(os.Stderr)
	log.Printf("scheduling-mcp starting: namespace=%s crew=%s nats=%s", namespace, crew, natsURL)

	nc, err := natsconn.ForURL(natsURL).Connect(
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
		nats.Name("kubemoot-scheduling-mcp"),
	)
	if err != nil {
		log.Fatalf("nats connect: %v", err)
	}
	defer func() {
		if err := nc.Drain(); err != nil {
			log.Printf("nats drain: %v", err)
		}
	}()

	js, err := nc.JetStream()
	if err != nil {
		log.Fatalf("jetstream: %v", err)
	}

	kv := natskv.New(js, record.BucketOf(crew))
	set := handlers.New(kv, namespace, crew)

	srv := &server.Server{
		Handlers:        set,
		ProtocolVersion: protocolVersion,
		ServerName:      serverName,
		ServerVersion:   serverVersion,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Print("scheduling-mcp shutting down")
		cancel()
	}()

	if err := srv.Run(ctx, os.Stdin, os.Stdout); err != nil && err != context.Canceled {
		log.Fatalf("server: %v", err)
	}
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
