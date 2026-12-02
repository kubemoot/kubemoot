package api_test

import (
	"context"
	"strings"

	"github.com/nats-io/nats.go/jetstream"
)

// dumpAll returns every key and value of every bucket and every message of
// every stream of the fixture's store.
func dumpAll(t interface{ Fatal(...any) }, f *fixture) string {
	js, err := jetstream.New(f.nc)
	if err != nil {
		t.Fatal(err)
	}
	return dumpBuckets(js, f.prefix) + dumpStreams(js, f.prefix)
}

func dumpBuckets(js jetstream.JetStream, prefix string) string {
	ctx := context.Background()
	var b strings.Builder
	names := js.KeyValueStoreNames(ctx)
	for name := range names.Name() {
		if !strings.HasPrefix(name, prefix+"_") {
			continue
		}
		kv, _ := js.KeyValue(ctx, name)
		keys, _ := kv.ListKeys(ctx)
		for k := range keys.Keys() {
			if e, err := kv.Get(ctx, k); err == nil {
				b.WriteString(name + " " + k + " " + string(e.Value()) + "\n")
			}
		}
	}
	return b.String()
}

func dumpStreams(js jetstream.JetStream, prefix string) string {
	ctx := context.Background()
	var b strings.Builder
	streams := js.ListStreams(ctx)
	for si := range streams.Info() {
		if !strings.HasPrefix(si.Config.Name, prefix+"_") || si.State.Msgs == 0 {
			continue
		}
		st, _ := js.Stream(ctx, si.Config.Name)
		for seq := si.State.FirstSeq; seq <= si.State.LastSeq; seq++ {
			if m, err := st.GetMsg(ctx, seq); err == nil {
				b.WriteString(si.Config.Name + " " + m.Subject + " " + string(m.Data) + "\n")
			}
		}
	}
	return b.String()
}
