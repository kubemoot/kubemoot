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

package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// lookupInOwnOrOperatorNamespace gets the object called name: in the namespace of the resource that
// asks, else in the operator's namespace, where the installation's own defaults live. It looks
// nowhere else: a namespace is an isolation boundary, so a resource never binds to another
// tenant's object. An object found in the asking namespace is the answer whatever its state; the
// operator's is not a fallback for it. It returns nil without an error when neither namespace has one.
func lookupInOwnOrOperatorNamespace[T client.Object](ctx context.Context, c client.Reader, namespace, name string, newObject func() T) (T, error) {
	for _, ns := range []string{namespace, operatorNamespace()} {
		obj := newObject()
		err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, obj)
		if err == nil {
			return obj, nil
		}
		if !errors.IsNotFound(err) {
			var none T
			return none, err
		}
	}
	var none T
	return none, nil
}
