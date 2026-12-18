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

package v1alpha1

// AskedCrewRef names a crew the operator asks a question. The operator asks through the door of
// the crew's Moot, under its own identity, and the crew's own rule decides whether it answers.
// Work is asked of a crew, never of one of its agents.
type AskedCrewRef struct {
	// Name is the crew's name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// Namespace is the crew's namespace, which holds the Moot whose door is asked. Empty means
	// the namespace of the object that names the crew.
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// ResolvedNamespace is the namespace to ask: the reference's own, else the namespace of the
// object that holds the reference.
func (r AskedCrewRef) ResolvedNamespace(owner string) string {
	if r.Namespace != "" {
		return r.Namespace
	}
	return owner
}
