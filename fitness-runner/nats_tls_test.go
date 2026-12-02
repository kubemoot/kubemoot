package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn/natstest"
)

func TestPutObjectWritesOverTLSWithCredentials(t *testing.T) {
	env := natstest.Start(t, natstest.Options{TLS: true, Auth: natstest.AuthUser, JetStream: true})
	t.Setenv(natsconn.EnvCAFile, env.Config.CAFile)
	t.Setenv(natsconn.EnvUser, env.Config.User)
	t.Setenv(natsconn.EnvPassword, env.Config.Password)

	// The operator creates the bucket; the runner only writes into it.
	nc, err := env.Config.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, _ := nc.JetStream()
	if _, err = js.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: "tls_artifacts"}); err != nil {
		t.Fatal(err)
	}
	if err := putObject(env.URL, "tls_artifacts", "ns/suite/run/s0-i0.json", []byte(`{}`)); err != nil {
		t.Fatalf("write with the CA and credentials from the environment: %v", err)
	}
}

func TestPutObjectNeverCreatesTheBucketAndWaitsForItWithABackoff(t *testing.T) {
	env := natstest.Start(t, natstest.Options{TLS: true, Auth: natstest.AuthUser, JetStream: true})
	t.Setenv(natsconn.EnvCAFile, env.Config.CAFile)
	t.Setenv(natsconn.EnvUser, env.Config.User)
	t.Setenv(natsconn.EnvPassword, env.Config.Password)
	first, attempts := bucketFirstWait, bucketAttempts
	bucketFirstWait, bucketAttempts = time.Millisecond, 3
	t.Cleanup(func() { bucketFirstWait, bucketAttempts = first, attempts })

	err := putObject(env.URL, "not_there", "k", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "not_there") {
		t.Fatalf("a missing bucket is an error that names it, got %v", err)
	}
	nc, cerr := env.Config.Connect()
	if cerr != nil {
		t.Fatal(cerr)
	}
	defer nc.Close()
	js, _ := nc.JetStream()
	if _, serr := js.ObjectStore("not_there"); serr == nil {
		t.Fatal("the runner created the bucket")
	}
}

func TestTheBucketIsWaitedForUntilTheOperatorCreatesIt(t *testing.T) {
	env := natstest.Start(t, natstest.Options{TLS: true, Auth: natstest.AuthUser, JetStream: true})
	t.Setenv(natsconn.EnvCAFile, env.Config.CAFile)
	t.Setenv(natsconn.EnvUser, env.Config.User)
	t.Setenv(natsconn.EnvPassword, env.Config.Password)
	first, attempts := bucketFirstWait, bucketAttempts
	bucketFirstWait, bucketAttempts = 50*time.Millisecond, 20
	t.Cleanup(func() { bucketFirstWait, bucketAttempts = first, attempts })
	go func() {
		time.Sleep(200 * time.Millisecond)
		nc, err := env.Config.Connect()
		if err != nil {
			return
		}
		defer nc.Close()
		js, _ := nc.JetStream()
		_, _ = js.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: "late"})
	}()
	if err := putObject(env.URL, "late", "k", []byte(`{}`)); err != nil {
		t.Fatalf("a bucket created meanwhile is bound: %v", err)
	}
}

func TestPutObjectWithoutTheOptionsFailsNamingTheServer(t *testing.T) {
	env := natstest.Start(t, natstest.Options{TLS: true, Auth: natstest.AuthUser, JetStream: true})

	err := putObject(env.URL, "tls_artifacts", "k", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), env.URL) {
		t.Fatalf("want a connection error naming %s, got %v", env.URL, err)
	}
}
