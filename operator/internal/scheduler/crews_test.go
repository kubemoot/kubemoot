/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package scheduler

import (
	"context"
	"errors"
	"testing"

	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// With no server the poller reads nothing, whatever crews exist, and a failing crew list is reported.
func TestTickListsCrewsAndReportsAFailingList(t *testing.T) {
	asked := 0
	p := New(nil, func(context.Context) ([]crewscope.Scope, error) { asked++; return nil, nil })
	if err := p.tick(context.Background()); err != nil || asked != 0 {
		t.Errorf("no pool, no crews asked: %v %d", err, asked)
	}
	fail := &Poller{Crews: func(context.Context) ([]crewscope.Scope, error) { return nil, errors.New("api down") }}
	fail.Pool = kubemootnats.NewSinglePool(kubemootnats.NewPublisher(""))
	if err := fail.tick(context.Background()); err == nil {
		t.Error("a crew list that fails is reported")
	}
}

func TestEachCrewHasItsOwnScheduleBucket(t *testing.T) {
	p := &Poller{}
	if p.bucketName() != "kubemoot_scheduled" {
		t.Errorf("default %q", p.bucketName())
	}
	p.bucket = "kubemoot_scheduled_alpha"
	if p.bucketName() != "kubemoot_scheduled_alpha" {
		t.Errorf("crew %q", p.bucketName())
	}
}
