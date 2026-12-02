/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BusAccess phases.
const (
	BusAccessPending = "Pending"
	BusAccessActive  = "Active"
	BusAccessExpired = "Expired"
	BusAccessFailed  = "Failed"
)

// BusAccessSpec asks for a short-lived credential to one namespace's NATS account, for a person
// troubleshooting. It is the break-glass path: there is no standing account that reads every
// namespace, and the system account holds no data.
type BusAccessSpec struct {
	// Namespace is the namespace whose account the credential opens.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace"`

	// Reason says why the access is needed. It is kept on the resource, in the operator's log and in
	// the event, which is the record of who looked at a namespace and for what.
	// +kubebuilder:validation:MinLength=10
	// +kubebuilder:validation:MaxLength=500
	Reason string `json:"reason"`

	// Duration is how long the credential works: 15 minutes by default, at most an hour.
	// +kubebuilder:default="15m"
	// +optional
	Duration *metav1.Duration `json:"duration,omitempty"`

	// Write lets the credential publish and change what the account holds. Unset means it reads
	// and lists, and changes nothing.
	// +optional
	Write bool `json:"write,omitempty"`
}

// BusAccessStatus is the credential that was issued.
type BusAccessStatus struct {
	// Phase is Pending until the credential exists, Active while it works, Expired after it ended,
	// and Failed when it could not be issued.
	// +optional
	Phase string `json:"phase,omitempty"`

	// Message says why the phase is what it is.
	// +optional
	Message string `json:"message,omitempty"`

	// ExpiresAt is when the credential stops working.
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// SecretName and SecretNamespace locate the Secret in the operator's namespace that holds the
	// credential (key nats.creds). It is removed when the access ends.
	// +optional
	SecretName string `json:"secretName,omitempty"`
	// +optional
	SecretNamespace string `json:"secretNamespace,omitempty"`

	// UserKey is the public key of the issued user: the name the server's logs and connection events
	// show for it, and what the operator revokes at the end.
	// +optional
	UserKey string `json:"userKey,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.spec.namespace`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Expires",type=date,JSONPath=`.status.expiresAt`

// BusAccess is a request for a short-lived, audited credential to one namespace's NATS account.
// Creating one needs a permission the install does not give anyone by default.
type BusAccess struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   BusAccessSpec   `json:"spec"`
	Status BusAccessStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// BusAccessList is a list of BusAccess.
type BusAccessList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []BusAccess `json:"items"`
}

func init() {
	registerTypes(&BusAccess{}, &BusAccessList{})
}
