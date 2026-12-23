/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// stopTimeout bounds the whole stop. It is shorter than the 30 seconds a pod gets
	// to end, so a cancelled run sends its stop before it is killed.
	stopTimeout = 25 * time.Second

	// stopRetryWait is the pause before a stop the crew answered with 409 is sent again:
	// the crew has taken the question and its discussion has not begun.
	stopRetryWait = time.Second
)

// stopUnanswered stops the conversation of a run that ended without an answer, whether the
// run was cancelled or ran out of time. A crew answers one question at a time, so a question
// nobody waits for would hold up every question behind it, the retry of this run included.
// It has a context of its own, because the run's context has ended by then. A stop that
// fails is only reported: the run has no answer either way.
func stopUnanswered(client *http.Client, endpoint, conversationID string) {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	fmt.Printf("[fitness-runner] unanswered question %s: %s\n", conversationID,
		stopNote(stopConversation(ctx, client, endpoint, conversationID, stopRetryWait)))
}

// stopNote says what became of a stop. The door confirms a stop within 30 seconds, longer
// than the runner waits, so a stop that ran out of time was sent and is not confirmed.
func stopNote(err error) string {
	switch {
	case err == nil:
		return "the crew no longer works on it"
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("stop sent, not confirmed: %v", err)
	default:
		return fmt.Sprintf("could not be stopped: %v", err)
	}
}

// stopConversation posts the stop, and posts it again while the crew answers 409.
func stopConversation(
	ctx context.Context, client *http.Client, endpoint, conversationID string, retryWait time.Duration,
) error {
	stopURL := strings.TrimRight(endpoint, "/") + "/" + conversationID + "/stop"
	for {
		status, err := postStop(ctx, client, stopURL)
		if err != nil {
			return err
		}
		if status != http.StatusConflict {
			return stopStatus(status)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the discussion had not begun before the time to stop it ran out: %w", ctx.Err())
		case <-time.After(retryWait):
		}
	}
}

// postStop sends one stop and returns the status of its answer.
func postStop(ctx context.Context, client *http.Client, stopURL string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, stopURL, nil)
	if err != nil {
		return 0, fmt.Errorf("create stop request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("POST %s: %w", stopURL, err)
	}
	return resp.StatusCode, resp.Body.Close()
}

// stopStatus accepts 200 (stopped, removed from the queue, or already finished) and 202
// (sent, not yet confirmed).
func stopStatus(status int) error {
	if status == http.StatusOK || status == http.StatusAccepted {
		return nil
	}
	return fmt.Errorf("the stop was answered with status %d", status)
}
