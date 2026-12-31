package api

import (
	"slices"
	"sync"
	"time"
)

// clockSkew allows for the gateway's clock and the NATS server's disagreeing slightly.
// A request is matched to its thread by request ID; time only bounds where a stream starts
// reading, and stands in for the match where no ID exists: a request queued by an older
// gateway, or a thread started by an older runtime, during an upgrade.
const clockSkew = 2 * time.Second

// requestLog remembers the requests this gateway queued for each conversation, so a stream
// opened without a request ID still finds the one its turn is about.
type requestLog struct {
	mu            sync.Mutex
	conversations map[string]conversationRequests
	ttl           time.Duration
	now           func() time.Time
}

// conversationRequests is what the log holds of one conversation.
type conversationRequests struct {
	// latest is when the latest request was queued.
	latest time.Time
	// requests are the identified requests, oldest first.
	requests []loggedRequest
}

// loggedRequest names one queued request and when it was queued.
type loggedRequest struct {
	id string
	at time.Time
}

func newRequestLog(ttl time.Duration) *requestLog {
	return &requestLog{conversations: map[string]conversationRequests{}, ttl: ttl, now: time.Now}
}

// record notes that a request for the conversation was queued now, returns that time,
// and forgets conversations older than the log's time to live.
func (l *requestLog) record(conversationID string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for id, c := range l.conversations {
		if now.Sub(c.latest) > l.ttl {
			delete(l.conversations, id)
		}
	}
	c := l.conversations[conversationID]
	c.latest = now
	l.conversations[conversationID] = c
	return now
}

// notBefore is the earliest time a thread for the conversation's latest request can
// have started, or the zero time when this gateway did not queue it.
func (l *requestLog) notBefore(conversationID string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.conversations[conversationID]
	if !ok {
		return time.Time{}
	}
	return c.latest.Add(-clockSkew)
}

// forget drops what the log noted of a conversation, such as one that was deleted.
func (l *requestLog) forget(conversationID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.conversations, conversationID)
}

// identify notes the ID of the request queued at at, dropping the conversation's IDs older
// than the log's time to live.
func (l *requestLog) identify(conversationID, requestID string, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.conversations[conversationID]
	kept := slices.DeleteFunc(c.requests, func(q loggedRequest) bool { return at.Sub(q.at) > l.ttl })
	c.requests = append(kept, loggedRequest{id: requestID, at: at})
	l.conversations[conversationID] = c
}

// find is the conversation's newest request that matches, and false when this gateway holds none.
func (l *requestLog) find(conversationID string, matches func(loggedRequest) bool) (loggedRequest, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, q := range slices.Backward(l.conversations[conversationID].requests) {
		if matches(q) {
			return q, true
		}
	}
	return loggedRequest{}, false
}
