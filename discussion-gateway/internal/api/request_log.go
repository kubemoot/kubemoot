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
	mu     sync.Mutex
	queued map[string]time.Time
	// ids are the conversation's requests, oldest first.
	ids map[string][]loggedRequest
	ttl time.Duration
	now func() time.Time
}

// loggedRequest names one queued request and when it was queued.
type loggedRequest struct {
	id string
	at time.Time
}

func newRequestLog(ttl time.Duration) *requestLog {
	return &requestLog{queued: map[string]time.Time{}, ttl: ttl, now: time.Now}
}

// record notes that a request for the conversation was queued now, returns that time,
// and forgets conversations older than the log's time to live.
func (l *requestLog) record(conversationID string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for id, t := range l.queued {
		if now.Sub(t) > l.ttl {
			delete(l.queued, id)
			delete(l.ids, id)
		}
	}
	l.queued[conversationID] = now
	return now
}

// notBefore is the earliest time a thread for the conversation's latest request can
// have started, or the zero time when this gateway did not queue it.
func (l *requestLog) notBefore(conversationID string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.queued[conversationID]
	if !ok {
		return time.Time{}
	}
	return t.Add(-clockSkew)
}

// forget drops what the log noted of a conversation, such as one that was deleted.
func (l *requestLog) forget(conversationID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.queued, conversationID)
	delete(l.ids, conversationID)
}

// identify notes the ID of the request queued at at, dropping the conversation's IDs older
// than the log's time to live.
func (l *requestLog) identify(conversationID, requestID string, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := slices.DeleteFunc(l.ids[conversationID], func(q loggedRequest) bool { return at.Sub(q.at) > l.ttl })
	if l.ids == nil {
		l.ids = map[string][]loggedRequest{}
	}
	l.ids[conversationID] = append(kept, loggedRequest{id: requestID, at: at})
}

// find is the conversation's newest request that matches, and false when this gateway holds none.
func (l *requestLog) find(conversationID string, matches func(loggedRequest) bool) (loggedRequest, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, q := range slices.Backward(l.ids[conversationID]) {
		if matches(q) {
			return q, true
		}
	}
	return loggedRequest{}, false
}
