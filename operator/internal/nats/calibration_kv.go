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
	"fmt"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/calibrationstore"
)

// calibrationKV is the calibration bucket as the publisher reaches it. The bucket is opened
// on each use, so a bucket the install's bootstrap job has not created yet, or a NATS that
// cannot be reached, is an error for that call and never a state the store remembers.
type calibrationKV struct{ p *Publisher }

// CalibrationStore is the store of what each model build was measured to cost on each
// accelerator class, over the publisher's connection.
func (p *Publisher) CalibrationStore() *calibrationstore.Store {
	return &calibrationstore.Store{KV: calibrationKV{p}}
}

func (c calibrationKV) open() (nats.KeyValue, error) {
	kv, err := c.p.keyValue(bus.CalibrationBucket)
	if err != nil {
		return nil, err
	}
	if kv == nil {
		return nil, fmt.Errorf("the %s bucket does not exist yet", bus.CalibrationBucket)
	}
	return kv, nil
}

func (c calibrationKV) Get(key string) (nats.KeyValueEntry, error) {
	kv, err := c.open()
	if err != nil {
		return nil, err
	}
	return kv.Get(key)
}

func (c calibrationKV) Create(key string, value []byte) (uint64, error) {
	kv, err := c.open()
	if err != nil {
		return 0, err
	}
	return kv.Create(key, value)
}

func (c calibrationKV) Update(key string, value []byte, last uint64) (uint64, error) {
	kv, err := c.open()
	if err != nil {
		return 0, err
	}
	return kv.Update(key, value, last)
}
