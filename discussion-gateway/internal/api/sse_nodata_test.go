package api

import (
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

func TestTheSynthesisEventSaysWhenNoDataWasObtained(t *testing.T) {
	for noData, want := range map[bool]bool{true: true, false: false} {
		meta := bus.DiscussionMessageMetadata{metaOutcome: outcomeNoAnswer}
		if noData {
			meta[metaNoData] = true
		}
		var got []SSEEvent
		translateAndEmit(bus.DiscussionMessage{MessageType: msgSynthesis, Content: "c", Metadata: meta},
			func(e SSEEvent) { got = append(got, e) })
		if len(got) != 1 || got[0].NoData != want || got[0].Outcome != outcomeNoAnswer {
			t.Errorf("noData %v: events %+v", noData, got)
		}
	}
}
