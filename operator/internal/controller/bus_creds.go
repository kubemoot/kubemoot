/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	"github.com/kubemoot/kubemoot/operator/internal/natspod"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

// crewIdentity is the identity of a crew-level component: the crew's, with no agent.
func crewIdentity(namespace, crew string) mesh.Identity {
	return mesh.Identity{Namespace: namespace, Crew: crew}
}

// CrewSecretName is the credential Secret of a crew-level component.
func CrewSecretName(crew, component string) string {
	return busacct.SecretName(busacct.ClassCrew, crew, component)
}

// MootDoorSecretName is the credential Secret of a Moot's door, in the Moot's namespace.
func MootDoorSecretName() string { return busacct.SecretName(busacct.ClassMoot, "door") }

// MootDoorUser is the user of a Moot's door: the one gateway that serves every crew of the namespace, so
// its profile holds the door profile of each of the namespace's crews. The credential is re-minted when the
// crew list changes.
func MootDoorUser(namespace string, crews []string, owner client.Object) busacct.ComponentUser {
	sorted := slices.Sorted(slices.Values(crews))
	return busacct.ComponentUser{
		Account: namespace, Namespace: namespace, Name: MootDoorSecretName(), Owner: owner,
		Spec: natsaccounts.UserSpec{Name: namespace + "/moot/door", Tags: []string{"component:door"},
			Permissions: mesh.DoorPermissions(namespace, sorted)},
	}
}

// MootStoreSecretName is the credential Secret of the store of the Moot of a namespace. It lives in the operator's
// namespace, beside the store's Deployment, and holds a user of the Moot's namespace account.
func MootStoreSecretName(namespace string) string {
	return busacct.SecretName(busacct.ClassStore, namespace)
}

// MootStoreUser is the user of a Moot's store: in the Moot's namespace account, with the profile of the store on the
// crews of that namespace. The Secret is in operatorNamespace.
func MootStoreUser(namespace, operatorNamespace string, crews []string) busacct.ComponentUser {
	return busacct.ComponentUser{
		Account: namespace, Namespace: operatorNamespace, Name: MootStoreSecretName(namespace),
		Spec: natsaccounts.UserSpec{Name: namespace + "/moot/store", Tags: []string{"component:store"},
			Permissions: mesh.MootStorePermissions(slices.Sorted(slices.Values(crews)))},
	}
}

// componentTagPrefix prefixes the component tag of a bus user.
const componentTagPrefix = "component:"

// AgentSecretName is the credential Secret of one component of an agent.
func AgentSecretName(crew, agent, component string) string {
	return busacct.SecretName(busacct.ClassAgent, crew, agent, component)
}

// CrewComponentUser is the user of a crew-level component (the door, a fitness Job, an MCP server).
func CrewComponentUser(namespace, crew, component string, owner client.Object) busacct.ComponentUser {
	id := crewIdentity(namespace, crew)
	return busacct.ComponentUser{
		Account: namespace, Namespace: namespace, Name: CrewSecretName(crew, component), Owner: owner,
		Spec: natsaccounts.UserSpec{Name: fmt.Sprintf("%s/%s/%s", namespace, crew, component),
			Tags: []string{"crew:" + crew, componentTagPrefix + component}, Permissions: id.CrewPermissions(component)},
	}
}

// AgentComponentUser is the user of the agent-runtime or the sidecar of one agent.
func AgentComponentUser(id mesh.Identity, component string, owner client.Object) busacct.ComponentUser {
	return busacct.ComponentUser{
		Account: id.Namespace, Namespace: id.Namespace, Name: AgentSecretName(id.Crew, id.Agent, component), Owner: owner,
		Spec: natsaccounts.UserSpec{Name: fmt.Sprintf("%s/%s/%s/%s", id.Namespace, id.Crew, id.Agent, component),
			Tags:        []string{"crew:" + id.Crew, "agent:" + id.Agent, componentTagPrefix + component},
			Permissions: id.CrewPermissions(component)},
	}
}

// applyBusCreds gives the named containers of a pod the credential Secret and the inbox prefix of
// their user, and the install's TLS settings. The credential is mounted into those containers
// only: a code sandbox's main container, which shares the pod's network, holds none.
func applyBusCreds(spec *corev1.PodSpec, secretName, inboxPrefix string, containers ...string) {
	natspod.FromEnv().ApplyCreds(spec, secretName, inboxPrefix, containers...)
}

// agentAddedOrRemoved passes the Agent events that change which consumers and credentials a
// namespace needs: an Agent appearing, going, or changing its crew.
var agentAddedOrRemoved = predicate.Funcs{
	CreateFunc: func(event.CreateEvent) bool { return true },
	DeleteFunc: func(event.DeleteEvent) bool { return true },
	UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetLabels()[labelCrew] != e.ObjectNew.GetLabels()[labelCrew]
	},
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// mootSpecChanged passes a Moot appearing, going, starting to be deleted, changing its spec, or the
// moment the namespace it owns is recorded.
var mootSpecChanged = predicate.Funcs{
	CreateFunc: func(event.CreateEvent) bool { return true },
	DeleteFunc: func(event.DeleteEvent) bool { return true },
	UpdateFunc: func(e event.UpdateEvent) bool {
		oldM, ok1 := e.ObjectOld.(*kubemootv1alpha1.Moot)
		newM, ok2 := e.ObjectNew.(*kubemootv1alpha1.Moot)
		if ok1 && ok2 && oldM.Status.Namespace != newM.Status.Namespace {
			return true
		}
		return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() ||
			e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
	},
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// namespaceTerminating passes a Namespace appearing and one that starts to terminate.
var namespaceTerminating = predicate.Funcs{
	CreateFunc: func(event.CreateEvent) bool { return true },
	DeleteFunc: func(event.DeleteEvent) bool { return true },
	UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
	},
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// natsAccessChanged passes an MCPServer or RAGSource appearing, going, or changing its annotations
// or its source: the events that change which credentials a namespace needs.
var natsAccessChanged = predicate.Funcs{
	CreateFunc: func(event.CreateEvent) bool { return true },
	DeleteFunc: func(event.DeleteEvent) bool { return true },
	UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() ||
			e.ObjectOld.GetAnnotations()[AnnotationNATSConnection] != e.ObjectNew.GetAnnotations()[AnnotationNATSConnection] ||
			e.ObjectOld.GetAnnotations()[AnnotationNATSCrew] != e.ObjectNew.GetAnnotations()[AnnotationNATSCrew] ||
			e.ObjectOld.GetLabels()[labelCrew] != e.ObjectNew.GetLabels()[labelCrew]
	},
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// ClusterSecretName is the credential Secret of a cluster-wide component, in the operator's namespace.
func ClusterSecretName(component string) string {
	return busacct.SecretName(busacct.ClassCluster, component)
}

// ClusterComponentUser is the user of a cluster-wide component in the KUBEMOOT account.
func ClusterComponentUser(namespace, component string) busacct.ComponentUser {
	return busacct.ComponentUser{
		Account: natsaccounts.KubemootAccountName, Namespace: namespace, Name: ClusterSecretName(component),
		Spec: natsaccounts.UserSpec{Name: "cluster/" + component, Tags: []string{componentTagPrefix + component},
			Permissions: mesh.ClusterPermissions(component)},
	}
}
