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

package promptlayers

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"
)

// CheckOverride reports why file over cannot replace file base: the runtime fills the same
// placeholders and matches the same markers in both, reads the same sections by name, and reads
// the same required fields of an answer. The nil result means over may replace base.
func CheckOverride(base, over File) error {
	if base.Use != over.Use {
		return fmt.Errorf("file %s is use %s in the base layer, not %s", base.Name, base.Use, over.Use)
	}
	if !sameSet(base.Meta.Placeholders, over.Meta.Placeholders) {
		return fmt.Errorf("file %s must declare the placeholders of the base file: %v (it declares %v)",
			base.Name, base.Meta.Placeholders, over.Meta.Placeholders)
	}
	if !sameSet(base.Meta.Marker, over.Meta.Marker) {
		return fmt.Errorf("file %s must declare the markers of the base file: %v (it declares %v)",
			base.Name, base.Meta.Marker, over.Meta.Marker)
	}
	if err := checkPlaceholdersUsed(over); err != nil {
		return err
	}
	if err := checkMarkersPresent(over); err != nil {
		return err
	}
	if err := checkSectionsPresent(base, over); err != nil {
		return err
	}
	if base.Use == UseSchema {
		return checkSchemaRequired(base, over)
	}
	return nil
}

var placeholderPattern = regexp.MustCompile(`\$\{([A-Za-z][A-Za-z0-9_.]*)\}`)

// checkPlaceholdersUsed refuses a text file whose ${names} are not the ones it declares, both
// ways: a name used and not declared would escape the comparison with the base, and a name
// declared and not used is a placeholder the runtime fills for nothing.
func checkPlaceholdersUsed(f File) error {
	if f.Use == UseSchema {
		return nil
	}
	var used []string
	for _, m := range placeholderPattern.FindAllStringSubmatch(f.Body, -1) {
		used = append(used, m[1])
	}
	if !sameSet(used, f.Meta.Placeholders) {
		return fmt.Errorf("file %s declares the placeholders %v and its text uses %v", f.Name, f.Meta.Placeholders, used)
	}
	return nil
}

// checkMarkersPresent refuses a file that declares a marker its text does not hold: the runtime
// would look for a string the model was never given.
func checkMarkersPresent(f File) error {
	for _, m := range f.Meta.Marker {
		if !strings.Contains(f.Body, m) {
			return fmt.Errorf("file %s declares the marker %q and its text does not contain it", f.Name, m)
		}
	}
	return nil
}

// checkSectionsPresent refuses a file that lacks a section the base file holds: the runtime
// reads a section by name, and a missing one fails the turn.
func checkSectionsPresent(base, over File) error {
	have := promptfiles.SectionNames(over.Body)
	for _, name := range promptfiles.SectionNames(base.Body) {
		if !slices.Contains(have, name) {
			return fmt.Errorf("file %s lacks the section %q of the base file", over.Name, name)
		}
	}
	return nil
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// Required lists the required fields a JSON Schema document names at its top level, and in the
// items of an array schema.
func Required(schema string) ([]string, error) {
	var doc struct {
		Required []string `json:"required"`
		Items    *struct {
			Required []string `json:"required"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(schema), &doc); err != nil {
		return nil, fmt.Errorf("not a JSON Schema document: %w", err)
	}
	if doc.Items != nil {
		return append(doc.Required, doc.Items.Required...), nil
	}
	return doc.Required, nil
}

func checkSchemaRequired(base, over File) error {
	want, err := Required(base.Body)
	if err != nil {
		return fmt.Errorf("base file %s: %w", base.Name, err)
	}
	got, err := Required(over.Body)
	if err != nil {
		return fmt.Errorf("file %s: %w", over.Name, err)
	}
	for _, field := range want {
		if !slices.Contains(got, field) {
			return fmt.Errorf("schema %s drops the required field %q of the base schema", over.Name, field)
		}
	}
	return nil
}
