package main

import (
	"testing"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/kubemoot/kubemoot/operator/internal/controller"
)

func TestWithLeaderElectionReleasesTheLeaseOnShutdown(t *testing.T) {
	f := managerFlags{
		enableLeaderElection: true,
		leaseDuration:        60 * time.Second,
		renewDeadline:        50 * time.Second,
		retryPeriod:          10 * time.Second,
	}
	o := withLeaderElection(ctrl.Options{HealthProbeBindAddress: ":8081"}, f)

	if !o.LeaderElection || !o.LeaderElectionReleaseOnCancel {
		t.Fatalf("leader election %v, release on cancel %v; want both true",
			o.LeaderElection, o.LeaderElectionReleaseOnCancel)
	}
	if o.LeaderElectionID != "7b551ae9.kubemoot.ai" {
		t.Errorf("lease ID %q changed; a new ID would let two operators lead during an upgrade", o.LeaderElectionID)
	}
	if *o.LeaseDuration != 60*time.Second || *o.RenewDeadline != 50*time.Second || *o.RetryPeriod != 10*time.Second {
		t.Errorf("durations %v/%v/%v do not follow the flags", *o.LeaseDuration, *o.RenewDeadline, *o.RetryPeriod)
	}
	if o.HealthProbeBindAddress != ":8081" {
		t.Errorf("other options were dropped: probe address %q", o.HealthProbeBindAddress)
	}
}

func TestWithLeaderElectionDisabled(t *testing.T) {
	o := withLeaderElection(ctrl.Options{}, managerFlags{})
	if o.LeaderElection {
		t.Error("leader election must stay off when the flag is off")
	}
}

func TestDriftWatch(t *testing.T) {
	t.Setenv(controller.SchedulingCrewEnv, "")
	if w := driftWatch(nil, nil); w != nil {
		t.Errorf("no crew should watch nothing: %v", w)
	}
	t.Setenv(controller.SchedulingCrewEnv, "not-a-crew")
	if w := driftWatch(nil, nil); w != nil {
		t.Errorf("a malformed crew should watch nothing: %v", w)
	}
	t.Setenv(controller.SchedulingCrewEnv, "kubemoot-scheduling/kubemoot-scheduling")
	w, ok := driftWatch(nil, nil).(controller.NATSDriftWatch)
	if !ok || w.Crew.Name != "kubemoot-scheduling" || w.Crew.Namespace != "kubemoot-scheduling" {
		t.Errorf("crew watch: %+v", w)
	}
}

func TestAnInstallThatNamesNoStoreImageWiresNoStore(t *testing.T) {
	t.Setenv(controller.EnvMootStoreImage, "")
	if mootStore[controller.StoreEndpoint]() != nil || mootStore[controller.CrewRetirement]() != nil {
		t.Fatal("a store address was wired though no store runs")
	}
	t.Setenv(controller.EnvMootStoreImage, "moot-store:1")
	finder := mootStore[controller.StoreEndpoint]()
	if finder == nil {
		t.Fatal("no stores are found though an image is named")
	}
	if got := finder("team-a"); got == nil || got.URL() != "http://moot-store.team-a.svc:8080" || got.Namespace() != "team-a" {
		t.Fatalf("the store of team-a: %v", got)
	}
}
