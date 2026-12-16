/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natssource

import (
	"context"
	"errors"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/conversationexport"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
)

// LineagePeers names the crews beside a crew in a conversation from the door's lineage records, which live in
// the namespace's owner bucket. A namespace with no such bucket has no calls between crews.
type LineagePeers struct{ js jetstream.JetStream }

var _ conversationexport.PeerCrews = LineagePeers{}

// NewLineagePeers reads lineage through js.
func NewLineagePeers(js jetstream.JetStream) LineagePeers { return LineagePeers{js: js} }

// Beside implements conversationexport.PeerCrews.
func (p LineagePeers) Beside(ctx context.Context, scope crewscope.Scope, id string) ([]crewscope.Scope, error) {
	kv, err := p.js.KeyValue(ctx, bus.ConversationOwnersBucket)
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	records, err := lineage.KV{Bucket: kv}.Of(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []crewscope.Scope
	for _, crew := range lineage.CrewsBeside(records, scope.Crew) {
		out = append(out, crewscope.Scope{Namespace: scope.Namespace, Crew: crew})
	}
	return out, nil
}

// WithLineage returns the source that also holds what the crews called from a conversation hold of it.
func (s *Source) WithLineage() conversationexport.Source {
	return conversationexport.WithPeers(s, NewLineagePeers(s.js))
}
