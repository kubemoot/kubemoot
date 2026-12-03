package controller

import (
	"reflect"
	"testing"
)

func TestMergeMetadataSetsDeclaredKeysAndTracksThem(t *testing.T) {
	out, keys, changed := mergeMetadata(map[string]string{"foreign": "x"}, map[string]string{"team": "a"}, nil, nil, nil)
	if !changed || !reflect.DeepEqual(out, map[string]string{"foreign": "x", "team": "a"}) || !reflect.DeepEqual(keys, []string{"team"}) {
		t.Fatalf("%v %v %v", out, keys, changed)
	}
}

func TestMergeMetadataRemovesOnlyWhatItAppliedBefore(t *testing.T) {
	current := map[string]string{"team": "a", "foreign": "x", "stale": "y"}
	out, keys, changed := mergeMetadata(current, map[string]string{"team": "a"}, nil, []string{"team", "stale"}, nil)
	if !changed || !reflect.DeepEqual(out, map[string]string{"team": "a", "foreign": "x"}) || !reflect.DeepEqual(keys, []string{"team"}) {
		t.Fatalf("%v %v %v", out, keys, changed)
	}
	// A key the operator never applied is never removed, declared or not.
	out, _, _ = mergeMetadata(map[string]string{"foreign": "x"}, nil, nil, nil, nil)
	if out["foreign"] != "x" {
		t.Error("a foreign key was stripped")
	}
}

func TestMergeMetadataDefaultsAreSoft(t *testing.T) {
	soft := map[string]string{podSecurityEnforceLabel: podSecurityEnforceDefault}
	// absent: set and tracked
	out, keys, _ := mergeMetadata(nil, nil, soft, nil, nil)
	if out[podSecurityEnforceLabel] != "baseline" || len(keys) != 1 {
		t.Fatalf("%v %v", out, keys)
	}
	// someone else set it: left alone, not tracked
	out, keys, changed := mergeMetadata(map[string]string{podSecurityEnforceLabel: "restricted"}, nil, soft, nil, nil)
	if changed || out[podSecurityEnforceLabel] != "restricted" || len(keys) != 0 {
		t.Fatalf("%v %v %v", out, keys, changed)
	}
	// the operator set it before: kept in sync with the default
	out, _, _ = mergeMetadata(map[string]string{podSecurityEnforceLabel: "privileged"}, nil, soft, []string{podSecurityEnforceLabel}, nil)
	if out[podSecurityEnforceLabel] != "baseline" {
		t.Errorf("%v", out)
	}
	// the Moot's own value wins over the default
	out, _, _ = mergeMetadata(nil, map[string]string{podSecurityEnforceLabel: "restricted"}, soft, nil, nil)
	if out[podSecurityEnforceLabel] != "restricted" {
		t.Errorf("%v", out)
	}
}

func TestMergeMetadataNeverWritesAnOwnershipLabel(t *testing.T) {
	out, keys, _ := mergeMetadata(nil, map[string]string{labelManagedBy: "x", "kubemoot.ai/moot": "other", "ok": "1"}, nil, nil, ownershipLabels)
	if len(out) != 1 || out["ok"] != "1" || !reflect.DeepEqual(keys, []string{"ok"}) {
		t.Fatalf("%v %v", out, keys)
	}
}
