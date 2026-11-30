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

// Package calibrationstore keeps what each model build was measured to cost on each
// class of accelerator, in the NATS KV bucket kubemoot_model_calibration. It is kept by
// build and class and never by server, so the figures survive an accelerator leaving: a
// returning accelerator of the same class serving the same build is not calibrated again.
// Writes are compare-and-set with jittered retries, as the model quality evidence's are.
package calibrationstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// writeAttempts bounds the compare-and-set retries of one entry.
const writeAttempts = 10

// retryDelay is the jittered exponential wait before attempt n+1: up to 20 ms doubling to
// 640 ms, at least half of it. A variable so tests do not sleep.
var retryDelay = func(attempt int) time.Duration {
	ceiling := 20 * time.Millisecond << min(attempt, 5)
	return ceiling/2 + time.Duration(rand.Int63n(int64(ceiling/2)+1))
}

// KV is the slice of a NATS KV bucket the store uses; nats.KeyValue satisfies it.
type KV interface {
	Get(key string) (nats.KeyValueEntry, error)
	Create(key string, value []byte) (uint64, error)
	Update(key string, value []byte, last uint64) (uint64, error)
}

// recentSamples is how many of the latest samples an entry keeps; older ones fall out.
const recentSamples = 20

// Setup is how a model was served when it was measured. Figures measured under one setup do
// not describe another, so a restore uses an entry only when every part matches. A part the
// status does not report is zero, and zero matches zero.
type Setup struct {
	Engine, EngineVersion string
	TensorParallelSize    int64
	MaxContext            int64
	AcceleratorCount      int64
}

// Sample is one calibration's figures for a build on a class. A zero figure was not measured.
// Server, Model and MeasuredAt are the measurement's id: a sample whose id is already in the
// entry is not added again, so a restart that sees the same calibration cannot count it twice.
type Sample struct {
	Build, Class              string
	Setup                     Setup
	Server, Model             string
	MeasuredAt                int64
	LoadSeconds               float64
	GenerationTokensPerSecond int64
	PromptTokensPerSecond     int64
}

// measured is a sample with a build, a class and at least one figure.
func (s Sample) measured() bool {
	return s.Build != "" && s.Class != "" &&
		(s.LoadSeconds > 0 || s.GenerationTokensPerSecond > 0 || s.PromptTokensPerSecond > 0)
}

// SetupOf is the setup an entry records.
func SetupOf(e bus.ModelCalibration) Setup {
	return Setup{Engine: e.Engine, EngineVersion: e.EngineVersion, TensorParallelSize: e.TensorParallelSize,
		MaxContext: e.MaxContext, AcceleratorCount: e.AcceleratorCount}
}

// Store reads and writes the entries.
type Store struct {
	KV  KV
	Now func() time.Time
}

// Class names an accelerator class by what the ModelServer status reports: the product
// and its memory in GiB, lower-cased with runs of other characters as one hyphen, such as
// nvidia-geforce-rtx-5090-32gib. With no memory reported there is no class, "", and
// nothing is kept or reused: an accelerator that cannot be described is measured itself.
func Class(product string, memoryMiB int64) string {
	if memoryMiB <= 0 {
		return ""
	}
	var b strings.Builder
	hyphen := true
	for _, r := range strings.ToLower(product) {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
			hyphen = false
		} else if !hyphen {
			b.WriteByte('-')
			hyphen = true
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = "accelerator"
	}
	return fmt.Sprintf("%s-%dgib", name, (memoryMiB+512)/1024)
}

// Get is the entry of the build on the class; ok is false when there is none. An entry
// that cannot be read is an error, never an entry.
func (s *Store) Get(build, class string) (entry bus.ModelCalibration, ok bool, err error) {
	if build == "" || class == "" {
		return bus.ModelCalibration{}, false, nil
	}
	raw, err := s.KV.Get(bus.CalibrationKey(build, class))
	if errors.Is(err, nats.ErrKeyNotFound) {
		return bus.ModelCalibration{}, false, nil
	}
	if err != nil {
		return bus.ModelCalibration{}, false, fmt.Errorf("get calibration of %s on %s: %w", build, class, err)
	}
	if err := json.Unmarshal(raw.Value(), &entry); err != nil {
		return bus.ModelCalibration{}, false, fmt.Errorf("read calibration of %s on %s: %w", build, class, err)
	}
	return entry, true, nil
}

// Record folds the sample into the entry: each figure is the mean over the calibrations
// that measured it, and a figure the sample lacks keeps the entry's. A sample with no
// figure at all records nothing. A write that loses the compare-and-set race is read
// again and retried.
func (s *Store) Record(sample Sample) error {
	if !sample.measured() {
		return nil
	}
	key := bus.CalibrationKey(sample.Build, sample.Class)
	for attempt := 0; attempt < writeAttempts; attempt++ {
		prev, revision, err := s.read(key)
		if err != nil {
			return err
		}
		if hasSample(prev, sample) {
			return nil
		}
		err = s.write(key, prev, revision, sample)
		if err == nil {
			return nil
		}
		if !errors.Is(err, nats.ErrKeyExists) && !isWrongSequence(err) {
			return fmt.Errorf("write %s: %w", key, err)
		}
		time.Sleep(retryDelay(attempt))
	}
	return fmt.Errorf("write %s: another writer kept changing it", key)
}

// read is the entry at the key and its revision; nil with revision 0 when there is none.
func (s *Store) read(key string) (*bus.ModelCalibration, uint64, error) {
	raw, err := s.KV.Get(key)
	if errors.Is(err, nats.ErrKeyNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("get %s: %w", key, err)
	}
	prev := &bus.ModelCalibration{}
	if err := json.Unmarshal(raw.Value(), prev); err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", key, err)
	}
	return prev, raw.Revision(), nil
}

// write creates the entry, or updates it from the revision it was read at.
func (s *Store) write(key string, prev *bus.ModelCalibration, revision uint64, sample Sample) error {
	value, err := json.Marshal(s.fold(prev, sample))
	if err != nil {
		return err
	}
	if prev == nil {
		_, err = s.KV.Create(key, value)
	} else {
		_, err = s.KV.Update(key, value, revision)
	}
	return err
}

// hasSample reports whether the entry already holds the sample's measurement.
func hasSample(prev *bus.ModelCalibration, sample Sample) bool {
	if prev == nil || SetupOf(*prev) != sample.Setup {
		return false
	}
	for _, e := range prev.Samples {
		if e.Server == sample.Server && e.Model == sample.Model && e.MeasuredAt == sample.MeasuredAt {
			return true
		}
	}
	return false
}

// fold is the entry with the sample in its window. An entry measured under another setup is
// replaced: its samples say nothing about this one. The figures are the means over the
// samples that measured them, each with its own count.
func (s *Store) fold(prev *bus.ModelCalibration, sample Sample) bus.ModelCalibration {
	var samples []bus.ModelCalibrationSamplesElem
	if prev != nil && SetupOf(*prev) == sample.Setup {
		samples = append(samples, prev.Samples...)
	}
	samples = append(samples, bus.ModelCalibrationSamplesElem{Server: sample.Server, Model: sample.Model,
		MeasuredAt: sample.MeasuredAt, LoadSeconds: sample.LoadSeconds,
		GenerationTokensPerSecond: sample.GenerationTokensPerSecond, PromptTokensPerSecond: sample.PromptTokensPerSecond})
	if over := len(samples) - recentSamples; over > 0 {
		samples = samples[over:]
	}
	next := bus.ModelCalibration{Build: sample.Build, Class: sample.Class, Engine: sample.Setup.Engine,
		EngineVersion: sample.Setup.EngineVersion, TensorParallelSize: sample.Setup.TensorParallelSize,
		MaxContext: sample.Setup.MaxContext, AcceleratorCount: sample.Setup.AcceleratorCount,
		Samples: samples, Count: int64(len(samples))}
	next.LoadSeconds, next.LoadCount = meanOf(samples, loadOf)
	gen, genN := meanOf(samples, generationOf)
	prompt, promptN := meanOf(samples, promptOf)
	next.GenerationTokensPerSecond, next.GenerationCount = int64(math.Round(gen)), genN
	next.PromptTokensPerSecond, next.PromptCount = int64(math.Round(prompt)), promptN
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	next.LastUpdated = now().UnixMilli()
	return next
}

type sampleElem = bus.ModelCalibrationSamplesElem

func loadOf(e sampleElem) float64       { return e.LoadSeconds }
func generationOf(e sampleElem) float64 { return float64(e.GenerationTokensPerSecond) }
func promptOf(e sampleElem) float64     { return float64(e.PromptTokensPerSecond) }

// meanOf is the mean of a figure over the samples that measured it (a positive value), and how many did.
func meanOf(samples []sampleElem, figure func(sampleElem) float64) (float64, int64) {
	var sum float64
	var n int64
	for _, e := range samples {
		if v := figure(e); v > 0 {
			sum += v
			n++
		}
	}
	if n == 0 {
		return 0, 0
	}
	return sum / float64(n), n
}

// isWrongSequence is true for the error of a compare-and-set that lost the race.
func isWrongSequence(err error) bool {
	var api *nats.APIError
	if errors.As(err, &api) && api.ErrorCode == nats.JSErrCodeStreamWrongLastSequence {
		return true
	}
	return err != nil && strings.Contains(err.Error(), "wrong last sequence")
}
