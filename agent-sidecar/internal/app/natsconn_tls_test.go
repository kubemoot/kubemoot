package app

import (
	"testing"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn/natstest"
)

func setSharedEnv(t *testing.T, c natsconn.Config) {
	t.Helper()
	t.Setenv(natsconn.EnvCAFile, c.CAFile)
	t.Setenv(natsconn.EnvUser, c.User)
	t.Setenv(natsconn.EnvPassword, c.Password)
}

func TestSidecarConnectsOverTLSWithTheSharedOptions(t *testing.T) {
	env := natstest.Start(t, natstest.Options{TLS: true, Auth: natstest.AuthUser})
	setSharedEnv(t, env.Config)

	opts, err := busOptions("")
	if err != nil {
		t.Fatal(err)
	}
	nc, err := nats.Connect(env.URL, opts...)
	if err != nil {
		t.Fatalf("connect with the cluster-wide options: %v", err)
	}
	nc.Close()
}

func TestSidecarWithoutTheOptionsIsRefused(t *testing.T) {
	env := natstest.Start(t, natstest.Options{TLS: true, Auth: natstest.AuthUser})
	setSharedEnv(t, natsconn.Config{})

	opts, err := busOptions("")
	if err != nil {
		t.Fatal(err)
	}
	if nc, err := nats.Connect(env.URL, opts...); err == nil {
		nc.Close()
		t.Fatal("a TLS server with credentials must refuse a bare client")
	}
}

func TestBusOptionsRefuseAContradictoryEnvironment(t *testing.T) {
	t.Setenv(natsconn.EnvClientCertFile, "/only/a/cert")
	if _, err := busOptions(""); err == nil {
		t.Fatal("a client certificate without its key must be refused at startup")
	}
}
