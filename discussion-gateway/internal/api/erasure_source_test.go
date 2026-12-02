package api

import (
	"encoding/json"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

func TestAFactIsFromTheConversationByItsThreadOrByTheConversationIdItself(t *testing.T) {
	fact := func(source string) []byte {
		raw, _ := json.Marshal(bus.CrewMemoryFact{Value: "v", LearnedInThread: source})
		return raw
	}
	threads := []string{"t1", "t2"}
	for name, c := range map[string]struct {
		value []byte
		want  bool
	}{
		"learned in one of its threads":                  {fact("t2"), true},
		"learned with no thread, sourced by the conv id": {fact("conv-x"), true},
		"learned in another conversation's thread":       {fact("t9"), false},
		"another conversation's id":                      {fact("conv-y"), false},
		"no source":                                      {fact(""), false},
		"not a fact":                                     {[]byte("{not json"), false},
	} {
		if got := factFromConversation(c.value, threads, "conv-x"); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if factFromConversation(fact(""), nil, "") {
		t.Error("an empty id matched a fact with no source")
	}
}
