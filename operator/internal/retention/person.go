/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package retention

import (
	"fmt"
	"time"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// DefaultPersonRetention is how long a fact about a person is kept when the installer opts
// in and names no window.
const DefaultPersonRetention = 30 * 24 * time.Hour

// PersonMemory resolves the crew's person-scope memory: whether it is on, and how long a
// fact is kept after it was last written. A crew that did not opt in has it off. An opt-in
// whose window is not usable (never, longer than MaxWindow, not a duration) is off and the
// error says why: a fact about a person is never kept on a guess about how long.
func PersonMemory(crew *kubemootv1alpha1.Crew) (window time.Duration, enabled bool, err error) {
	m := crew.Spec.Memory
	if m == nil || m.PersonScope == nil || !m.PersonScope.Enabled {
		return 0, false, nil
	}
	text := string(m.PersonScope.Retention)
	if text == "" {
		return DefaultPersonRetention, true, nil
	}
	window, err = finiteWindow("memory.personScope.retention", text)
	if err != nil {
		return 0, false, fmt.Errorf("person memory stays off: %w", err)
	}
	return window, true, nil
}
