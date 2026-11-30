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

package nats

import (
	"testing"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/calibrationstore"
)

const (
	kvTestBuild = "hf:qwen/qwen3-8b@r1"
	kvTestClass = "rtx-5090-32gib"
)

// A bucket the bootstrap job has not created yet is an error for that call, never an empty
// store, so the operator measures instead of restoring from nothing.
func TestAMissingCalibrationBucketIsAnErrorNotAnEmptyStore(t *testing.T) {
	p, _ := jetStreamPublisher(t)
	store := p.CalibrationStore()
	if _, ok, err := store.Get(kvTestBuild, kvTestClass); ok || err == nil {
		t.Errorf("a missing bucket must be an error on read: ok=%v err=%v", ok, err)
	}
	err := store.Record(calibrationstore.Sample{Build: kvTestBuild, Class: kvTestClass, Server: "s", Model: "m",
		MeasuredAt: 1, GenerationTokensPerSecond: 50})
	if err == nil {
		t.Error("a missing bucket must be an error on write")
	}
}

// Once the bucket exists, a record is read back through the same connection.
func TestTheCalibrationStoreWritesAndReadsThroughTheBucket(t *testing.T) {
	p, js := jetStreamPublisher(t)
	if _, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: bus.CalibrationBucket, History: 1}); err != nil {
		t.Fatal(err)
	}
	store := p.CalibrationStore()
	if err := store.Record(calibrationstore.Sample{Build: kvTestBuild, Class: kvTestClass, Server: "s", Model: "m",
		MeasuredAt: 1, LoadSeconds: 9, GenerationTokensPerSecond: 50, PromptTokensPerSecond: 900}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.Get(kvTestBuild, kvTestClass)
	if err != nil || !ok || got.GenerationTokensPerSecond != 50 || got.LoadSeconds != 9 {
		t.Errorf("entry = %+v ok=%v err=%v", got, ok, err)
	}
	// A second writer's update of the same entry goes through compare-and-set.
	if err := store.Record(calibrationstore.Sample{Build: kvTestBuild, Class: kvTestClass, Server: "s2", Model: "m",
		MeasuredAt: 2, GenerationTokensPerSecond: 70}); err != nil {
		t.Fatal(err)
	}
	if got, _, _ = store.Get(kvTestBuild, kvTestClass); got.GenerationTokensPerSecond != 60 || got.Count != 2 {
		t.Errorf("entry = %+v", got)
	}
}
