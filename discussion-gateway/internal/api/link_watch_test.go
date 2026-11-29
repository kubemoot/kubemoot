package api

import (
	"context"
	"testing"
	"time"
)

func TestLinkOutageIsLostOnlyAfterTheBoundOfAnUnbrokenOutage(t *testing.T) {
	var o linkOutage
	t0 := time.Unix(1000, 0)
	bound := 10 * time.Second
	steps := []struct {
		at   time.Duration
		up   bool
		lost bool
	}{
		{0, true, false},
		{1 * time.Second, false, false},
		{9 * time.Second, false, false},
		{9500 * time.Millisecond, true, false}, // back: the outage ends
		{10 * time.Second, false, false},       // a new outage starts here
		{19 * time.Second, false, false},
		{20 * time.Second, false, true},
		{21 * time.Second, false, true},
	}
	for _, s := range steps {
		if got := o.lost(s.up, t0.Add(s.at), bound); got != s.lost {
			t.Fatalf("at %v up=%v: lost = %v, want %v", s.at, s.up, got, s.lost)
		}
	}
}

func TestWatchLinkFiresWhenTheConnectionIsGoneAndStaysQuietWhileItIsUp(t *testing.T) {
	nc, js := jetStreamServer(t)

	lost := watchLink(context.Background(), js, 300*time.Millisecond)
	select {
	case <-lost:
		t.Fatal("link reported lost while connected")
	case <-time.After(5 * linkPoll):
	}
	nc.Close()
	select {
	case <-lost:
	case <-time.After(10 * time.Second):
		t.Fatal("link not reported lost after the connection closed")
	}
}
