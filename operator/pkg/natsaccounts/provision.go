/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

const (
	kib = int64(1024)
	mib = 1024 * kib
)

// AssetLimits are the sizes of the assets of one crew. Every stream and bucket has a size: an
// account's cap is the sum of what its streams may hold, and a stream with no size is refused.
type AssetLimits struct {
	DiscussMaxAge      time.Duration
	DiscussMaxMessages int64
	DiscussMaxBytes    int64
	WorkspaceMaxBytes  int64
	FitnessMaxAge      time.Duration
	FitnessMaxBytes    int64
}

// DefaultAssetLimits are the limits of a crew when the install sets none.
func DefaultAssetLimits() AssetLimits {
	return AssetLimits{
		DiscussMaxAge: 24 * time.Hour, DiscussMaxMessages: 5000, DiscussMaxBytes: 128 * mib,
		WorkspaceMaxBytes: 128 * mib,
		FitnessMaxAge:     168 * time.Hour, FitnessMaxBytes: 64 * mib,
	}
}

const (
	coordinatorLogBytes = 64 * mib
	requestQueueBytes   = 16 * mib
	recruitQueueBytes   = 1 * mib
	chatStreamBytes     = 16 * mib
	ownersBucketBytes   = 8 * mib
)

// CrewReserved is the storage a crew's assets reserve in its account: the server counts the size
// each stream may grow to against the account's cap, whether or not it is used. A cap of N bytes
// holds N / CrewReserved crews, after the namespace's chat stream.
func (l AssetLimits) CrewReserved() int64 {
	total := l.DiscussMaxBytes + coordinatorLogBytes + requestQueueBytes + recruitQueueBytes +
		l.WorkspaceMaxBytes + l.FitnessMaxBytes
	for _, b := range (kvSet{}).specs() {
		total += b.maxBytes
	}
	return total
}

// NamespaceReserved is what a namespace's account reserves for assets that belong to no crew.
func NamespaceReserved() int64 { return chatStreamBytes + ownersBucketBytes }

// kvSpec is one KV bucket of a crew.
type kvSpec struct {
	name     string
	ttl      time.Duration
	history  uint8
	maxValue int32
	maxBytes int64
	// markerTTL turns on a time to live for each value (the liaison sets one on every write); the bucket's own
	// expiry is then only the longest any value can live.
	markerTTL time.Duration
}

const (
	fiveYears       = 5 * 365 * 24 * time.Hour
	liaisonBackstop = 400 * 24 * time.Hour
)

func (i kvSet) specs() []kvSpec {
	id := i.id
	return []kvSpec{
		{id.StateBucket(), 300 * time.Second, 1, 0, 2 * mib, 0},
		{id.LatencyBucket(), 0, 1, 0, 1 * mib, 0},
		{id.ConversationsBucket(), fiveYears, 1, int32(64 * kib), 64 * mib, 0},
		{id.LeasesBucket(), 15 * time.Second, 1, 0, 1 * mib, 0},
		{id.ScheduledBucket(), fiveYears, 1, int32(64 * kib), 4 * mib, 0},
		{id.ResumesBucket(), 0, 1, 0, 4 * mib, 0},
	}
}

type kvSet struct{ id mesh.Identity }

// EnsureCrewAssets creates every stream and bucket of the crew in the account the connection
// belongs to, or brings an existing one to the limits. It is the only place that creates them:
// no agent-side user may.
func EnsureCrewAssets(ctx context.Context, nc *nats.Conn, namespace, crew string, lim AssetLimits) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	id := mesh.Identity{Namespace: namespace, Crew: crew}
	steps := []func() error{
		func() error { return ensureStreams(ctx, js, id, lim) },
		func() error { return EnsureRequestConsumer(ctx, nc, id) },
		func() error { return ensureKV(ctx, js, id) },
		func() error { return ensureObjects(ctx, js, id, lim) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return fmt.Errorf("crew %s/%s: %w", namespace, crew, err)
		}
	}
	return nil
}

// CrewStreams are the streams of one crew. Every subject list is a wildcard: nats-server 2.15 also stores in a
// stream a message a consumer delivers to one of the stream's LITERAL subjects, so a stream with a literal subject
// could be written by any component that may create a consumer and name a delivery subject. A wildcard subject is
// not written that way (TestAConsumersDeliveryIsNotCapturedByAStream pins it).
func CrewStreams(id mesh.Identity, lim AssetLimits) []jetstream.StreamConfig {
	return []jetstream.StreamConfig{
		{Name: id.DiscussStream(), Subjects: []string{id.DiscussWildcard()}, Retention: jetstream.LimitsPolicy,
			MaxAge: lim.DiscussMaxAge, MaxMsgs: lim.DiscussMaxMessages, MaxBytes: lim.DiscussMaxBytes},
		{Name: id.CoordinatorStream(), Subjects: []string{fmt.Sprintf("kubemoot.coordinator.%s.%s.>", id.Namespace, id.Crew)},
			Retention: jetstream.LimitsPolicy, MaxAge: 24 * time.Hour, MaxMsgs: 100000, MaxMsgsPerSubject: 512,
			MaxBytes: coordinatorLogBytes},
		{Name: id.RequestStream(), Subjects: []string{fmt.Sprintf("kubemoot.request.%s.%s.>", id.Namespace, id.Crew)},
			Retention: jetstream.WorkQueuePolicy, MaxAge: 24 * time.Hour, MaxMsgs: 1000, MaxBytes: requestQueueBytes},
		{Name: id.RecruitStream(), Subjects: []string{fmt.Sprintf("kubemoot.recruit.%s.%s.>", id.Namespace, id.Crew)},
			Retention: jetstream.WorkQueuePolicy, MaxAge: 24 * time.Hour, MaxMsgs: 64, MaxBytes: recruitQueueBytes},
	}
}

func ensureStreams(ctx context.Context, js jetstream.JetStream, id mesh.Identity, lim AssetLimits) error {
	for _, c := range CrewStreams(id, lim) {
		c.Storage, c.Replicas, c.Discard = jetstream.FileStorage, 1, jetstream.DiscardOld
		if _, err := js.CreateOrUpdateStream(ctx, c); err != nil {
			return fmt.Errorf("stream %s: %w", c.Name, err)
		}
	}
	return nil
}

func ensureKV(ctx context.Context, js jetstream.JetStream, id mesh.Identity) error {
	for _, b := range (kvSet{id}).specs() {
		_, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
			Bucket: b.name, TTL: b.ttl, History: b.history, MaxValueSize: b.maxValue, MaxBytes: b.maxBytes,
			Storage: jetstream.FileStorage, Replicas: 1,
		})
		if err != nil {
			return fmt.Errorf("bucket %s: %w", b.name, err)
		}
	}
	return nil
}

func ensureObjects(ctx context.Context, js jetstream.JetStream, id mesh.Identity, lim AssetLimits) error {
	for _, o := range []jetstream.ObjectStoreConfig{
		{Bucket: id.WorkspaceBucket(), TTL: 48 * time.Hour, MaxBytes: lim.WorkspaceMaxBytes},
		{Bucket: id.FitnessBucket(), TTL: lim.FitnessMaxAge, MaxBytes: lim.FitnessMaxBytes},
	} {
		o.Storage, o.Replicas = jetstream.FileStorage, 1
		if _, err := js.CreateOrUpdateObjectStore(ctx, o); err != nil {
			return fmt.Errorf("object store %s: %w", o.Bucket, err)
		}
	}
	return nil
}

// EnsureNamespaceAssets creates what a namespace's account holds that belongs to no crew: the chat
// stream and the bucket of conversation owner records.
func EnsureNamespaceAssets(ctx context.Context, nc *nats.Conn) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	_, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: bus.ChatStream,
		Subjects:  []string{"kubemoot.chat.>"},
		Retention: jetstream.LimitsPolicy, MaxAge: 168 * time.Hour, MaxMsgs: 5000, MaxBytes: chatStreamBytes,
		Storage: jetstream.FileStorage, Replicas: 1, Discard: jetstream.DiscardOld})
	if err != nil {
		return err
	}
	_, err = js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: bus.ConversationOwnersBucket,
		TTL: fiveYears, History: 1, MaxValueSize: int32(4 * kib), MaxBytes: ownersBucketBytes,
		Storage: jetstream.FileStorage, Replicas: 1})
	return err
}

// RequestAckWait is how long the queue waits to hear about a request it handed to the coordinator before it
// offers it again. It is short because a coordinator that is alive says so: while a discussion runs, the agent
// runtime's RequestQueueConsumer sends an in-progress acknowledgement a few times per RequestAckWait, which restarts
// the wait, so a long discussion is never offered twice. A coordinator that died without returning the request
// goes quiet and the next one takes the request within RequestAckWait, so the one-at-a-time queue is never held by
// a consumer that is gone. The runtime reads this value from the consumer it binds; it does not repeat it.
// requestMaxDeliver is how many times a request is offered.
const (
	RequestAckWait    = time.Minute
	requestMaxDeliver = 3
)

// EnsureRequestConsumer creates the durable pull consumer the crew's coordinator takes requests from: one request at
// a time, filtered on the one subject the door publishes to. The operator makes it; the coordinator only fetches
// from it and acknowledges, so no agent-side user may create a consumer on the request stream.
func EnsureRequestConsumer(ctx context.Context, nc *nats.Conn, id mesh.Identity) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	_, err = js.CreateOrUpdateConsumer(ctx, id.RequestStream(), jetstream.ConsumerConfig{
		Durable: id.RequestConsumer(), FilterSubject: fmt.Sprintf("kubemoot.request.%s.%s.q", id.Namespace, id.Crew),
		AckPolicy: jetstream.AckExplicitPolicy, AckWait: RequestAckWait, MaxAckPending: 1, MaxDeliver: requestMaxDeliver,
		MaxWaiting: 512,
	})
	if err != nil {
		return fmt.Errorf("consumer %s: %w", id.RequestConsumer(), err)
	}
	return nil
}

// EnsureAgentConsumers creates the agent-runtime's and the sidecar's durable push consumers. The
// delivery subject of each sits under the component's own inbox prefix, the one subject it may
// subscribe to besides the discussion. The operator creates them: an agent only binds.
func EnsureAgentConsumers(ctx context.Context, nc *nats.Conn, id mesh.Identity) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	for _, c := range []struct {
		name, deliver string
		filters       []string
	}{
		{id.AgentConsumerName(), id.AgentDeliverSubject(), []string{id.DiscussWildcard()}},
		{id.ConsumerName(), id.SidecarDeliverSubject(), id.DiscussFilters()},
	} {
		_, err = js.CreateOrUpdateConsumer(ctx, id.DiscussStream(), jetstream.ConsumerConfig{
			Durable: c.name, DeliverPolicy: jetstream.DeliverNewPolicy, DeliverSubject: c.deliver,
			AckPolicy: jetstream.AckExplicitPolicy, AckWait: mesh.ConsumerAckWait, MaxDeliver: 3,
			InactiveThreshold: 24 * time.Hour, FilterSubjects: c.filters,
		})
		if err != nil {
			return fmt.Errorf("consumer %s: %w", c.name, err)
		}
	}
	return nil
}

// DeleteCrewAssets removes every asset of a crew. A missing asset is not an error.
func DeleteCrewAssets(ctx context.Context, nc *nats.Conn, namespace, crew string) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	id := mesh.Identity{Namespace: namespace, Crew: crew}
	var errs []error
	for _, s := range []string{id.DiscussStream(), id.CoordinatorStream(), id.RequestStream(), id.RecruitStream()} {
		errs = append(errs, ignoreMissing(js.DeleteStream(ctx, s)))
	}
	for _, b := range (kvSet{id}).specs() {
		errs = append(errs, ignoreMissing(js.DeleteKeyValue(ctx, b.name)))
	}
	for _, o := range []string{id.WorkspaceBucket(), id.FitnessBucket()} {
		errs = append(errs, ignoreMissing(js.DeleteObjectStore(ctx, o)))
	}
	return errors.Join(errs...)
}

// DeleteAllAssets deletes every stream in the account the connection is in, which covers every KV
// bucket (KV_*) and object store (OBJ_*) too, since JetStream keeps them as streams, and returns
// an error if any remains. It is the first step of deleting a Moot's data: dropping the account
// alone can leave the stream files on the server's disk. An account with no JetStream is not an error.
func DeleteAllAssets(ctx context.Context, nc *nats.Conn) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	names := js.StreamNames(ctx)
	var errs []error
	for name := range names.Name() {
		errs = append(errs, ignoreMissing(js.DeleteStream(ctx, name)))
	}
	if err := names.Err(); err != nil && !errors.Is(err, jetstream.ErrJetStreamNotEnabledForAccount) {
		return err
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	left := js.StreamNames(ctx)
	for name := range left.Name() {
		return fmt.Errorf("stream %q is still in the account after its deletion", name)
	}
	return nil
}

// NoJetStream reports whether err is the server's answer, or silence, for an account that has no JetStream. A server
// whose JetStream is down is silent in the same way, so a caller that must tell the two apart needs more evidence.
func NoJetStream(err error) bool {
	return errors.Is(err, nats.ErrNoResponders) || errors.Is(err, jetstream.ErrJetStreamNotEnabledForAccount)
}

func ignoreMissing(err error) error {
	if errors.Is(err, jetstream.ErrStreamNotFound) || errors.Is(err, jetstream.ErrBucketNotFound) ||
		errors.Is(err, jetstream.ErrNoStreamResponse) {
		return nil
	}
	return err
}

// ClusterLimits are the sizes of the cluster-wide assets.
type ClusterLimits struct {
	// PlacementLease is the TTL of the placement service's leader lease.
	PlacementLease time.Duration
}

// EnsureClusterAssets creates the assets of the KUBEMOOT account: what the placement service, the
// scheduler, the door's token store and the operator share across namespaces. No crew's user holds
// a grant on any of them; a crew reaches placement through the placement service over HTTP.
func EnsureClusterAssets(ctx context.Context, nc *nats.Conn, lim ClusterLimits) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	if lim.PlacementLease <= 0 {
		lim.PlacementLease = 15 * time.Second
	}
	streams := []jetstream.StreamConfig{
		{Name: "KUBEMOOT_CHRONICLE", Subjects: []string{"kubemoot.chronicle.>"},
			MaxAge: 720 * time.Hour, MaxMsgs: 10000, MaxBytes: 128 * mib},
		{Name: "KUBEMOOT_QUALITY", Subjects: []string{"kubemoot.quality.>"},
			MaxAge: 720 * time.Hour, MaxMsgs: 10000, MaxBytes: 16 * mib},
		{Name: "KUBEMOOT_OPERATOR", Subjects: []string{"kubemoot.operator.>"},
			MaxAge: 168 * time.Hour, MaxMsgs: 10000, MaxBytes: 64 * mib},
	}
	for _, c := range streams {
		c.Retention, c.Storage, c.Replicas, c.Discard = jetstream.LimitsPolicy, jetstream.FileStorage, 1, jetstream.DiscardOld
		if _, err = js.CreateOrUpdateStream(ctx, c); err != nil {
			return fmt.Errorf("stream %s: %w", c.Name, err)
		}
	}
	return ensureClusterKV(ctx, js, lim)
}

func ensureClusterKV(ctx context.Context, js jetstream.JetStream, lim ClusterLimits) error {
	for _, b := range []kvSpec{
		{name: bus.ServerTicketsBucket, ttl: 10 * time.Minute, history: 1, maxValue: 4096, maxBytes: 4 * mib},
		{name: "kubemoot_model_demand", ttl: 6 * time.Hour, history: 1, maxValue: 4096, maxBytes: 8 * mib},
		{name: bus.PerformanceBucket, history: 1, maxValue: int32(32 * kib), maxBytes: 64 * mib},
		{name: bus.QualityBucket, history: 1, maxValue: int32(8 * kib), maxBytes: 16 * mib},
		{name: bus.CalibrationBucket, history: 1, maxValue: int32(4 * kib), maxBytes: 4 * mib},
		// The Moot budget meter: two small keys per Moot, the limits (operator) and the use (placement service).
		{name: bus.MootBudgetBucket, history: 1, maxValue: 1024, maxBytes: 1 * mib},
		{name: "kubemoot_placement_leader", ttl: lim.PlacementLease, history: 1, maxValue: 1024, maxBytes: 1 * mib},
		{name: "kubemoot_server_state", history: 1, maxBytes: 4 * mib},
		// The liaison's three buckets (crew-liaison/internal/tokenstore): a sealed record is far smaller than 16KiB,
		// and every value carries its own life, so the bucket's expiry is only an upper bound.
		{name: mesh.LiaisonTokensBucket, ttl: liaisonBackstop, history: 1, maxValue: int32(16 * kib), maxBytes: 64 * mib,
			markerTTL: time.Minute},
		{name: mesh.LiaisonDoorBucket, ttl: liaisonBackstop, history: 1, maxValue: int32(16 * kib), maxBytes: 64 * mib,
			markerTTL: time.Minute},
		{name: mesh.LiaisonAccountsBucket, ttl: liaisonBackstop, history: 1, maxValue: int32(16 * kib), maxBytes: 64 * mib,
			markerTTL: time.Minute},
	} {
		_, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: b.name, TTL: b.ttl, History: b.history,
			MaxValueSize: b.maxValue, MaxBytes: b.maxBytes, LimitMarkerTTL: b.markerTTL, Storage: jetstream.FileStorage,
			Replicas: 1})
		if err != nil {
			return fmt.Errorf("bucket %s: %w", b.name, err)
		}
	}
	return nil
}

// Sizes of the Moot store's assets, counted against the namespace's storage cap.
const (
	storeBucketBytes     = 32 * mib
	storeStreamBytes     = 64 * mib
	storeCrewBucketBytes = 16 * mib
)

// MootStoreReserved is what the Moot store's assets reserve in the namespace's account for the crews
// named.
func MootStoreReserved(crews int) int64 {
	n := int64(len(bus.MootStoreKVKinds))*storeBucketBytes + 2*storeStreamBytes
	return n + int64(crews)*(storeCrewBucketBytes+storeStreamBytes)
}

// EnsureMootStoreAssets creates the Moot store's buckets and streams in the namespace's account, and a
// record in its meta bucket for each crew (the store lists the crews from there, since its user may
// list no bucket). The store binds these and creates nothing. The audit stream is append-only by its
// configuration: the store's contract has no way to change it. What the store keeps for a crew in leaving, one that is
// being deleted, stays until the crew is gone, and nothing is made for it.
func EnsureMootStoreAssets(ctx context.Context, nc *nats.Conn, crews, leaving []string) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	for _, kind := range bus.MootStoreKVKinds {
		name := bus.MootStoreName(bus.MootStorePrefix, kind)
		if _, err = js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: name,
			Storage: jetstream.FileStorage, Replicas: 1, MaxBytes: storeBucketBytes}); err != nil {
			return fmt.Errorf("store bucket %s: %w", kind, err)
		}
	}
	for _, st := range []struct {
		kind       string
		appendOnly bool
	}{{"turns", false}, {"audit", true}} {
		if _, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: bus.MootStoreStream(st.kind),
			Subjects: []string{bus.MootStoreSubject(st.kind)}, Storage: jetstream.FileStorage, Replicas: 1,
			MaxBytes: storeStreamBytes, DenyDelete: st.appendOnly, DenyPurge: st.appendOnly}); err != nil {
			return fmt.Errorf("store stream %s: %w", st.kind, err)
		}
	}
	meta, err := js.KeyValue(ctx, bus.MootStoreName(bus.MootStorePrefix, "meta"))
	if err != nil {
		return err
	}
	for _, crew := range crews {
		if err = ensureStoreCrew(ctx, js, meta, crew); err != nil {
			return err
		}
	}
	return pruneStoreCrews(ctx, js, meta, slices.Concat(crews, leaving))
}

// pruneStoreCrews removes the store's assets and meta record of every crew that is no longer in the list: a crew that
// is gone leaves nothing behind for the store to list and then fail to reach.
func pruneStoreCrews(ctx context.Context, js jetstream.JetStream, meta jetstream.KeyValue, crews []string) error {
	keys, err := meta.Keys(ctx)
	if err != nil {
		if errors.Is(err, jetstream.ErrNoKeysFound) {
			return nil
		}
		return err
	}
	var errs []error
	for _, key := range keys {
		crew, ok := strings.CutPrefix(key, bus.MootStoreCrewKeyPrefix)
		if !ok || slices.Contains(crews, crew) {
			continue
		}
		errs = append(errs,
			ignoreMissing(js.DeleteKeyValue(ctx, bus.MootStoreName(bus.MootStorePrefix, "cfact", crew))),
			ignoreMissing(js.DeleteStream(ctx, bus.MootStoreName(bus.MootStorePrefix, "fit", crew))))
		if errors.Join(errs...) == nil {
			errs = append(errs, meta.Purge(ctx, key))
		}
	}
	return errors.Join(errs...)
}

func ensureStoreCrew(ctx context.Context, js jetstream.JetStream, meta jetstream.KeyValue, crew string) error {
	bucket := bus.MootStoreName(bus.MootStorePrefix, "cfact", crew)
	if _, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: bucket,
		Storage: jetstream.FileStorage, Replicas: 1, MaxBytes: storeCrewBucketBytes}); err != nil {
		return fmt.Errorf("store bucket for crew %s: %w", crew, err)
	}
	fit := bus.MootStoreName(bus.MootStorePrefix, "fit", crew)
	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: fit,
		Subjects: []string{bus.MootStorePrefix + ".fit." + crew + ".>"}, Storage: jetstream.FileStorage, Replicas: 1,
		MaxBytes: storeStreamBytes}); err != nil {
		return fmt.Errorf("store stream for crew %s: %w", crew, err)
	}
	_, err := meta.Put(ctx, bus.MootStoreCrewKeyPrefix+crew, []byte(crew))
	return err
}
