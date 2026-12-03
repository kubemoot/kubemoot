package controller

import (
	"reflect"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func TestMergeMetadataSetsDeclaredKeysAndTracksThem(t *testing.T) {
	out, keys, changed := mergeMetadata(map[string]string{mootTestForeign: "x"}, map[string]string{mootTestTeamKey: "a"}, nil, nil, nil)
	if !changed || !reflect.DeepEqual(out, map[string]string{mootTestForeign: "x", mootTestTeamKey: "a"}) || !reflect.DeepEqual(keys, []string{mootTestTeamKey}) {
		t.Fatalf("%v %v %v", out, keys, changed)
	}
}

func TestMergeMetadataRemovesOnlyWhatItAppliedBefore(t *testing.T) {
	current := map[string]string{mootTestTeamKey: "a", mootTestForeign: "x", mootTestStale: "y"}
	out, keys, changed := mergeMetadata(current, map[string]string{mootTestTeamKey: "a"}, nil, []string{mootTestTeamKey, mootTestStale}, nil)
	if !changed || !reflect.DeepEqual(out, map[string]string{mootTestTeamKey: "a", mootTestForeign: "x"}) || !reflect.DeepEqual(keys, []string{mootTestTeamKey}) {
		t.Fatalf("%v %v %v", out, keys, changed)
	}
	// A key the operator never applied is never removed, declared or not.
	out, _, _ = mergeMetadata(map[string]string{mootTestForeign: "x"}, nil, nil, nil, nil)
	if out[mootTestForeign] != "x" {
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
	out, keys, changed := mergeMetadata(map[string]string{podSecurityEnforceLabel: mootTestRestricted}, nil, soft, nil, nil)
	if changed || out[podSecurityEnforceLabel] != mootTestRestricted || len(keys) != 0 {
		t.Fatalf("%v %v %v", out, keys, changed)
	}
	// the operator set it before: kept in sync with the default
	out, _, _ = mergeMetadata(map[string]string{podSecurityEnforceLabel: "privileged"}, nil, soft, []string{podSecurityEnforceLabel}, nil)
	if out[podSecurityEnforceLabel] != "baseline" {
		t.Errorf("%v", out)
	}
	// the Moot's own value wins over the default
	out, _, _ = mergeMetadata(nil, map[string]string{podSecurityEnforceLabel: mootTestRestricted}, soft, nil, nil)
	if out[podSecurityEnforceLabel] != mootTestRestricted {
		t.Errorf("%v", out)
	}
}

func TestMergeMetadataNeverWritesAnOwnershipLabel(t *testing.T) {
	out, keys, _ := mergeMetadata(nil, map[string]string{labelManagedBy: "x", kubemootv1alpha1.MootNamespaceLabel: mootTestRival, "ok": "1"}, nil, nil, ownershipLabels)
	if len(out) != 1 || out["ok"] != "1" || !reflect.DeepEqual(keys, []string{"ok"}) {
		t.Fatalf("%v %v", out, keys)
	}
}
