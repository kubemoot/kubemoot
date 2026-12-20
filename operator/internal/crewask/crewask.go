/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package crewask asks a crew a question through its Moot's door, the way every other asker does:
// POST /api/v1/discussions/<crew>, then the answer from the conversation's stream. The operator asks
// under its own identity, its ServiceAccount token, and the crew's own rule decides whether it answers.
// Callers depend on the Asker interface, never on the protocol.
package crewask

import (
	"context"
	"errors"
	"fmt"
)

// Ref names the crew to ask.
type Ref struct {
	// Namespace is the crew's namespace, the Moot whose door is asked.
	Namespace string
	// Name is the crew's name.
	Name string
}

// String is the reference as namespace/name.
func (r Ref) String() string { return r.Namespace + "/" + r.Name }

// Asker asks a crew one question and returns its answer.
type Asker interface {
	// Ask returns the crew's answer, or an error that wraps ErrRefused, ErrUnreachable or ErrNoAnswer.
	Ask(ctx context.Context, crew Ref, question string) (string, error)
}

// The three ways a question goes unanswered.
var (
	// ErrRefused means the door or the crew's rule refused the asker (401 or 403).
	ErrRefused = errors.New("the crew refused the question")
	// ErrUnreachable means the door could not be reached or does not know the crew.
	ErrUnreachable = errors.New("the crew's door is unreachable")
	// ErrNoAnswer means the question was accepted and the crew ended it without an answer.
	ErrNoAnswer = errors.New("the crew gave no answer")
	// ErrTokenUnreadable means the asker's own ServiceAccount token could not be read, so no question
	// was sent. It is not a refusal: the door never saw the asker.
	ErrTokenUnreadable = errors.New("the asker's token could not be read")
)

// Reasons are the condition reasons for the three failures, and the reason of an answered question.
const (
	ReasonAnswered    = "Answered"
	ReasonRefused     = "Refused"
	ReasonUnreachable = "Unreachable"
	ReasonNoAnswer    = "NoAnswer"
	// ReasonTokenUnreadable is the reason when the asker's token could not be read.
	ReasonTokenUnreadable = "TokenUnreadable"
)

// ReasonOf is the condition reason for the error an Asker returned: Answered for nil.
func ReasonOf(err error) string {
	switch {
	case err == nil:
		return ReasonAnswered
	case errors.Is(err, ErrRefused):
		return ReasonRefused
	case errors.Is(err, ErrTokenUnreadable):
		return ReasonTokenUnreadable
	case errors.Is(err, ErrUnreachable):
		return ReasonUnreachable
	default:
		return ReasonNoAnswer
	}
}

// wrapFormat joins a sentinel error and the detail of what happened.
const wrapFormat = "%w: %s"

func refused(format string, args ...any) error {
	return fmt.Errorf(wrapFormat, ErrRefused, fmt.Sprintf(format, args...))
}

func unreachable(format string, args ...any) error {
	return fmt.Errorf(wrapFormat, ErrUnreachable, fmt.Sprintf(format, args...))
}

func tokenUnreadable(format string, args ...any) error {
	return fmt.Errorf(wrapFormat, ErrTokenUnreadable, fmt.Sprintf(format, args...))
}

func noAnswer(format string, args ...any) error {
	return fmt.Errorf(wrapFormat, ErrNoAnswer, fmt.Sprintf(format, args...))
}
