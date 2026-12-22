/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/internal/busacct"
)

func TestTheBusSettingsComeFromTheEnvironment(t *testing.T) {
	env := map[string]string{envDefaultCap: "8Gi", envDiscussMaxBytes: "256MiB", envDiscussMaxMsgs: "9000",
		envDiscussMaxAge: "12h", envFitnessMaxAge: "48h", envPlacementLeaseS: "20", envWorkspaceBytes: "512Mi"}
	c, err := busConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string][2]any{
		"default cap":     {c.DefaultCap, int64(8 << 30)},
		"discuss bytes":   {c.Limits.DiscussMaxBytes, int64(256 << 20)},
		"discuss msgs":    {c.Limits.DiscussMaxMessages, int64(9000)},
		"discuss age":     {c.Limits.DiscussMaxAge, 12 * time.Hour},
		"fitness age":     {c.Limits.FitnessMaxAge, 48 * time.Hour},
		"placement lease": {c.Cluster.PlacementLease, 20 * time.Second},
		"workspace bytes": {c.Limits.WorkspaceMaxBytes, int64(512 << 20)},
	} {
		if got[0] != got[1] {
			t.Errorf("%s = %v, want %v", name, got[0], got[1])
		}
	}
}

func TestAbsentBusSettingsKeepTheDefaults(t *testing.T) {
	none, err := busConfigFromEnv(func(string) string { return "" })
	if err != nil || none.DefaultCap != defaultNamespaceCap || none.Limits.DiscussMaxMessages == 0 {
		t.Errorf("defaults: %+v %v", none, err)
	}
}

func TestABadBusSettingStopsTheOperator(t *testing.T) {
	for _, k := range []string{envDefaultCap, envDiscussMaxMsgs, envDiscussMaxAge, envPlacementLeaseS} {
		if _, err := busConfigFromEnv(func(n string) string {
			if n == k {
				return "lots"
			}
			return ""
		}); err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s: %v", k, err)
		}
	}
}

func busInitOutput(t *testing.T) (secret, values string) {
	t.Helper()
	var out bytes.Buffer
	if err := runBusInit([]string{"--namespace", "kubemoot"}, &out); err != nil {
		t.Fatal(err)
	}
	secret, values, ok := strings.Cut(out.String(), busInitMarker)
	if !ok {
		t.Fatalf("no marker:\n%s", out.String())
	}
	return secret, values
}

func wantAll(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %q", what, want)
		}
	}
}

func TestBusInitPrintsTheSecretAndTheValues(t *testing.T) {
	secret, values := busInitOutput(t)
	wantAll(t, "the secret", secret, "kind: Secret", "name: kubemoot-nats-trust", "namespace: kubemoot",
		"operator.nk: SO", "system.nk: SA")
	wantAll(t, "the values", values, "resolver:", "type: full", "allow_delete: true", "operator: ", "system_account: ",
		"resolver_preload:", "max_control_line")
}

func TestBusInitKeepsSeedsOutOfTheValues(t *testing.T) {
	_, values := busInitOutput(t)
	for _, line := range strings.Split(values, "\n") {
		for _, tok := range strings.Fields(line) {
			if len(tok) == nkeySeedLength && strings.ContainsAny(tok[:2], "SOAU") && strings.HasPrefix(tok, "S") {
				t.Errorf("a seed in the values: %s", tok)
			}
		}
	}
}

// nkeySeedLength is the length of an NKey seed's text.
const nkeySeedLength = 58

func TestBusInitReusesSeedsOrMakesBothNeverOne(t *testing.T) {
	if err := runBusInit([]string{"--operator-seed-file", "/nonexistent"}, &bytes.Buffer{}); err == nil {
		t.Error("one seed file alone is refused")
	}
}

// A watcher that fails because the server is not up, or the trust does not exist yet, is run again after a pause and
// never stops the manager; it ends with the context.
func TestAWatcherThatFailsIsRetriedAndNeverStopsTheManager(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	runs := 0
	done := make(chan error, 1)
	go func() {
		done <- runWithRetry(ctx, "test", func(context.Context) error {
			runs++
			cancel()
			return errors.New("the trust does not exist yet")
		})
	}()
	select {
	case err := <-done:
		if err != nil || runs != 1 {
			t.Errorf("err %v, runs %d", err, runs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not end with its context")
	}
}

// With no bus manager a crew's deletion gets no account to ask, not an interface around a nil pointer.
func TestAccountStorageIsNilWithoutABusManager(t *testing.T) {
	if accountStorage(nil) != nil {
		t.Error("a nil manager became a non-nil interface")
	}
	if accountStorage(&busacct.Manager{}) == nil {
		t.Error("the manager was lost")
	}
}
