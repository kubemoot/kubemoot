/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"fmt"
	"time"

	"github.com/nats-io/nkeys"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// KubemootAccountName is the account of the cluster-wide services: the placement service, the
// door's token store, the dashboard's observer, and the operator's own connection for them.
const KubemootAccountName = "KUBEMOOT"

// WakeSubject is the request subject a crew's agent asks the operator to wake or release a model
// on. It is the one subject space the KUBEMOOT account offers every namespace account.
const WakeSubject = bus.ModelLifecycleSubjectPrefix + ">"

// FeedKinds are the subject families of a namespace the live feed carries. The dashboard reads them
// and publishes nothing.
var FeedKinds = []string{"discuss", "lifecycle", "chat"}

// FeedSubject is one family of a namespace's feed: kubemoot.<kind>.<namespace>.>.
func FeedSubject(kind, namespace string) string {
	return fmt.Sprintf("kubemoot.%s.%s.>", kind, namespace)
}

// FeedLocal is where the KUBEMOOT account sees that subject: from.<namespace>.<subject>, so the
// observer can tell the namespaces apart.
func FeedLocal(kind, namespace string) string {
	return fmt.Sprintf("from.%s.%s", namespace, FeedSubject(kind, namespace))
}

// PublicKey is the public key of an account seed.
func PublicKey(seed []byte) (string, error) {
	kp, err := nkeys.FromSeed(seed)
	if err != nil {
		return "", err
	}
	return kp.PublicKey()
}

// NamespaceAccountSpec is the account of one namespace: the storage cap, the live feed it offers
// (each export requires an activation token, which only the KUBEMOOT account is given), and the
// wake service it takes from the KUBEMOOT account.
func NamespaceAccountSpec(namespace string, diskBytes int64, kubemootPublic string,
	revoked map[string]time.Time) AccountSpec {
	spec := AccountSpec{Name: namespace, DiskBytes: diskBytes}
	for _, k := range FeedKinds {
		spec.Exports = append(spec.Exports,
			Export{Name: "feed-" + k, Subject: FeedSubject(k, namespace), ApprovalRequired: true})
	}
	spec.Imports = []Import{{Name: "wake", From: kubemootPublic, Subject: WakeSubject, Service: true}}
	spec.Revoked = revoked
	return spec
}

// KubemootAccountSpec is the cluster account. It offers the wake service to every namespace and
// imports each namespace's feed with the activation token that namespace signed for it.
func KubemootAccountSpec(diskBytes int64, feeds []Import) AccountSpec {
	return AccountSpec{
		Name: KubemootAccountName, DiskBytes: diskBytes,
		Exports: []Export{{Name: "wake", Subject: WakeSubject, Service: true}},
		Imports: feeds,
	}
}

// FeedImports is what the KUBEMOOT account imports from one namespace: each family of the feed,
// with the activation token the namespace account signed for the KUBEMOOT account.
func FeedImports(ns *Account, namespace, kubemootPublic string) ([]Import, error) {
	out := make([]Import, 0, len(FeedKinds))
	for _, k := range FeedKinds {
		token, err := ns.Activation(kubemootPublic, FeedSubject(k, namespace), false)
		if err != nil {
			return nil, err
		}
		out = append(out, Import{Name: fmt.Sprintf("feed-%s-%s", k, namespace), From: ns.Public,
			Subject: FeedSubject(k, namespace), Local: FeedLocal(k, namespace), Token: token})
	}
	return out, nil
}
