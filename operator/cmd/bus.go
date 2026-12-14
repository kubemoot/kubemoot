/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"

	ctrl "sigs.k8s.io/controller-runtime"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	"github.com/kubemoot/kubemoot/operator/internal/controller"
	"github.com/kubemoot/kubemoot/operator/internal/crewactivity"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

// The chart gives the operator the sizes of what each crew and namespace may hold on the bus.
const (
	envDefaultCap       = "KUBEMOOT_BUS_DEFAULT_STORAGE_CAP"
	envDiscussMaxAge    = "KUBEMOOT_BUS_DISCUSS_MAX_AGE"
	envDiscussMaxMsgs   = "KUBEMOOT_BUS_DISCUSS_MAX_MESSAGES"
	envDiscussMaxBytes  = "KUBEMOOT_BUS_DISCUSS_MAX_BYTES"
	envWorkspaceBytes   = "KUBEMOOT_BUS_WORKSPACE_MAX_BYTES"
	envFitnessMaxAge    = "KUBEMOOT_BUS_FITNESS_MAX_AGE"
	envFitnessMaxBytes  = "KUBEMOOT_BUS_FITNESS_MAX_BYTES"
	envPlacementLeaseS  = "KUBEMOOT_PLACEMENT_LEASE_SECONDS"
	defaultNamespaceCap = 4 << 30
)

// busConfig is what the bus manager is built from.
type busConfig struct {
	DefaultCap int64
	Limits     natsaccounts.AssetLimits
	Cluster    natsaccounts.ClusterLimits
}

// busConfigFromEnv reads the sizes from the environment; a value that is absent keeps the default and
// one that cannot be read is an error, so a typo in the chart stops the operator rather than being
// ignored.
func busConfigFromEnv(get func(string) string) (busConfig, error) {
	c := busConfig{DefaultCap: defaultNamespaceCap, Limits: natsaccounts.DefaultAssetLimits()}
	for _, p := range []struct {
		env string
		set func(string) error
	}{
		{envDefaultCap, bytesInto(&c.DefaultCap)},
		{envDiscussMaxBytes, bytesInto(&c.Limits.DiscussMaxBytes)},
		{envWorkspaceBytes, bytesInto(&c.Limits.WorkspaceMaxBytes)},
		{envFitnessMaxBytes, bytesInto(&c.Limits.FitnessMaxBytes)},
		{envDiscussMaxMsgs, intInto(&c.Limits.DiscussMaxMessages)},
		{envDiscussMaxAge, durationInto(&c.Limits.DiscussMaxAge)},
		{envFitnessMaxAge, durationInto(&c.Limits.FitnessMaxAge)},
		{envPlacementLeaseS, secondsInto(&c.Cluster.PlacementLease)},
	} {
		v := get(p.env)
		if v == "" {
			continue
		}
		if err := p.set(v); err != nil {
			return busConfig{}, fmt.Errorf("%s=%q: %w", p.env, v, err)
		}
	}
	return c, nil
}

// bytesInto reads a size the way the chart writes it: 256MiB, 1GiB, or a plain number of bytes
// (Kubernetes quantities such as 256Mi are read too).
func bytesInto(dst *int64) func(string) error {
	return func(v string) error {
		q, err := resource.ParseQuantity(strings.TrimSuffix(v, "B"))
		if err != nil {
			return err
		}
		*dst = q.Value()
		return nil
	}
}

func intInto(dst *int64) func(string) error {
	return func(v string) error {
		n, err := strconv.ParseInt(v, 10, 64)
		*dst = n
		return err
	}
}

func durationInto(dst *time.Duration) func(string) error {
	return func(v string) error {
		d, err := time.ParseDuration(v)
		*dst = d
		return err
	}
}

func secondsInto(dst *time.Duration) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(v)
		*dst = time.Duration(n) * time.Second
		return err
	}
}

// newBusManager builds the manager that signs accounts and mints credentials, reaching the server
// with the install's TLS settings.
func newBusManager(c client.Client, namespace string, cfg busConfig) *busacct.Manager {
	return &busacct.Manager{
		Client: c, OperatorNamespace: namespace, DefaultCap: cfg.DefaultCap, Limits: cfg.Limits, Cluster: cfg.Cluster,
		Dial: func(opts ...nats.Option) (*nats.Conn, error) {
			conf := natsconn.FromEnv(os.Getenv)
			if conf.URL == "" {
				conf.URL = os.Getenv("NATS_URL")
			}
			return conf.Connect(opts...)
		},
	}
}

// newBusPool builds the operator's connections, one per account.
func newBusPool(m *busacct.Manager) *kubemootnats.Pool {
	return kubemootnats.NewPool("", m.ConnectOptions)
}

// crewScopes lists every crew of the cluster, for the runnables that read each crew's own bucket.
func crewScopes(c client.Reader) func(context.Context) ([]crewscope.Scope, error) {
	return crewScopesWhere(c, func(*kubemootv1alpha1.Crew) bool { return true })
}

// ephemeralCrews lists the ephemeral crews that are not going, with the time each was formed: the crews
// whose activity the operator records.
func ephemeralCrews(c client.Reader) crewactivity.CrewLister {
	return func(ctx context.Context) ([]crewactivity.Followed, error) {
		var list kubemootv1alpha1.CrewList
		if err := c.List(ctx, &list); err != nil {
			return nil, err
		}
		out := make([]crewactivity.Followed, 0, len(list.Items))
		for i := range list.Items {
			crew := &list.Items[i]
			if !crew.DeletionTimestamp.IsZero() || !crew.IsEphemeral() {
				continue
			}
			if s, err := crewscope.New(crew.Namespace, crew.Name); err == nil {
				out = append(out, crewactivity.Followed{Scope: s, Formed: crew.CreationTimestamp.Time})
			}
		}
		return out, nil
	}
}

func crewScopesWhere(
	c client.Reader, keep func(*kubemootv1alpha1.Crew) bool,
) func(context.Context) ([]crewscope.Scope, error) {
	return func(ctx context.Context) ([]crewscope.Scope, error) {
		var list kubemootv1alpha1.CrewList
		if err := c.List(ctx, &list); err != nil {
			return nil, err
		}
		out := make([]crewscope.Scope, 0, len(list.Items))
		for i := range list.Items {
			if !list.Items[i].DeletionTimestamp.IsZero() || !keep(&list.Items[i]) {
				continue
			}
			if s, err := crewscope.New(list.Items[i].Namespace, list.Items[i].Name); err == nil {
				out = append(out, s)
			}
		}
		return out, nil
	}
}

// crewNamesOf lists the names of a namespace's standing crews, for the retention cleanup's check of which
// conversations a crew of the namespace still holds.
func crewNamesOf(c client.Reader) func(string) ([]string, error) {
	return func(namespace string) ([]string, error) {
		var list kubemootv1alpha1.CrewList
		if err := c.List(context.Background(), &list, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		out := make([]string, 0, len(list.Items))
		for i := range list.Items {
			out = append(out, list.Items[i].Name)
		}
		return out, nil
	}
}

// mustSetupBus builds the bus manager and the operator's connections from the environment, and exits when
// the settings cannot be read. The returned function closes both.
func mustSetupBus(mgr ctrl.Manager) (*busacct.Manager, *kubemootnats.Pool, func()) {
	cfg, err := busConfigFromEnv(os.Getenv)
	if err != nil {
		setupLog.Error(err, "unable to read the bus settings")
		os.Exit(1)
	}
	m := newBusManager(mgr.GetClient(), controller.OperatorNamespace(), cfg)
	pool := newBusPool(m)
	return m, pool, func() { pool.Close(); m.Close() }
}

// runWithRetry runs a watcher until ctx ends, and runs it again after a pause when it fails: the NATS server not
// being up yet, or the trust not existing yet (bus-init not run), is a state to wait out, never a reason to stop
// the manager.
func runWithRetry(ctx context.Context, name string, run func(context.Context) error) error {
	const pause = 30 * time.Second
	for ctx.Err() == nil {
		if err := run(ctx); err != nil && ctx.Err() == nil {
			setupLog.Info("a watcher is not running yet; it retries", "watcher", name, "error", err.Error(),
				"retryIn", pause.String())
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
	return nil
}
