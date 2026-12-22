/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
)

// MootDataRemover deletes the data of a Moot that lives outside its namespace, which the namespace's
// deletion does not reach.
type MootDataRemover interface {
	// RemoveNamespaceData deletes the data of the Moot that owned the namespace. Deleting what is
	// already gone is not an error.
	RemoveNamespaceData(ctx context.Context, namespace string) error
}

// NATSDataRemover deletes a Moot's NATS data in two steps, in order: every stream, KV bucket and object
// store of the Moot's account (so no JetStream file stays on the server's disk, which dropping the
// account alone does not promise), then the account itself with its Secret and the store's credential
// copy. The store's forgotten records, audit and conversation records are streams and buckets of the
// account, and its hash key is a Secret of the namespace, so they go in the first step or with the namespace.
type NATSDataRemover struct {
	Pool   *kubemootnats.Pool
	Bus    *busacct.Manager
	Client client.Client
}

// RemoveNamespaceData implements MootDataRemover.
func (d *NATSDataRemover) RemoveNamespaceData(ctx context.Context, namespace string) error {
	accounts, err := d.Bus.Namespaces(ctx)
	if err != nil {
		return fmt.Errorf("list the bus accounts: %w", err)
	}
	if slices.Contains(accounts, namespace) {
		err = forgiveEmptyAccount(ctx, d.Bus, namespace, d.Pool.RemoveNamespaceAssets(ctx, namespace))
		if err != nil {
			return fmt.Errorf("delete the streams and buckets of the account of %s: %w", namespace, err)
		}
		if err := d.Bus.DeleteNamespace(ctx, namespace); err != nil {
			return fmt.Errorf("delete the bus account of %s: %w", namespace, err)
		}
		d.Pool.Forget(namespace)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: MootStoreSecretName(namespace), Namespace: d.Bus.OperatorNamespace}}
	return client.IgnoreNotFound(d.Client.Delete(ctx, secret))
}
