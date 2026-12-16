/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package conversationexport

import (
	"context"
	"errors"

	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// PeerCrews names the other crews that hold threads of a conversation because a crew called them from it.
type PeerCrews interface {
	Beside(ctx context.Context, scope crewscope.Scope, id string) ([]crewscope.Scope, error)
}

// WithPeers is a Source that adds, to what the crew holds of a conversation, what the crews it called hold:
// a call between crews puts a thread of another crew into the conversation, and an export that left it out
// would hand the person less than their conversation. A crew that no longer holds its part is skipped, as
// the export treats any expired part; a store that cannot be read is an error.
func WithPeers(base Source, peers PeerCrews) Source { return peerSource{base: base, peers: peers} }

type peerSource struct {
	base  Source
	peers PeerCrews
}

// Held implements Source.
func (s peerSource) Held(ctx context.Context, scope crewscope.Scope, id string) (Held, error) {
	held, err := s.base.Held(ctx, scope, id)
	if err != nil {
		return Held{}, err
	}
	beside, err := s.peers.Beside(ctx, scope, id)
	if err != nil {
		return Held{}, err
	}
	for _, peer := range beside {
		more, err := s.base.Held(ctx, peer, id)
		if errors.Is(err, ErrNotHeld) {
			continue
		}
		if err != nil {
			return Held{}, err
		}
		held = merge(held, more)
	}
	return held, nil
}

// merge adds what another crew holds. The turns follow the first crew's, since the threads are told apart by id.
func merge(into, more Held) Held {
	into.Turns = append(into.Turns, more.Turns...)
	into.Files = append(into.Files, more.Files...)
	for thread, receipt := range more.Receipts {
		if into.Receipts == nil {
			into.Receipts = map[string][]byte{}
		}
		into.Receipts[thread] = receipt
	}
	for thread, messages := range more.Messages {
		if into.Messages == nil {
			into.Messages = map[string][]Message{}
		}
		into.Messages[thread] = messages
	}
	return into
}
