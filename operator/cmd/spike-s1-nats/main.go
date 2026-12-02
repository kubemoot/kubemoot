/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Command spike-s1-nats starts the SPIKE S1 server: an embedded nats-server in operator mode with
// one namespace account, the KUBEMOOT account and the system account, two crews' assets and every
// component's user. It writes manifest.json beside the creds, prints READY and runs until its
// standard input closes. Spike code, not for merge.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

func main() {
	layout := flag.String("layout", "crew", "shared or crew")
	dir := flag.String("dir", "", "working directory")
	flag.Parse()
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "-dir is required")
		os.Exit(2)
	}
	crews := []natsaccounts.Crew{{Name: "alpha", Agent: "scout"}, {Name: "bravo", Agent: "ranger"}}
	env, err := natsaccounts.Start(*dir, natsaccounts.Layout(*layout), "team", crews)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer env.Close()
	m := map[string]any{"url": env.URL, "layout": *layout, "namespace": "team", "creds": env.Creds,
		"feedLocal": env.FeedLocal(), "log": filepath.Join(*dir, "server.log")}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err = os.WriteFile(filepath.Join(*dir, "manifest.json"), b, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("READY", filepath.Join(*dir, "manifest.json"))
	_, _ = io.Copy(io.Discard, os.Stdin)
}
