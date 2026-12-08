/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package mesh

import "github.com/kubemoot/kubemoot/operator/pkg/bus"

// The cluster-wide components, each a user of the KUBEMOOT account. No crew's user holds a grant on
// any bucket they use: a crew reaches placement through the placement service over HTTP.
const (
	ClusterPlacement   = "placement"
	ClusterAccelerator = "accelerator"
	ClusterLiaison     = "liaison"
	ClusterObserver    = "observer"
)

// ClusterComponents lists the cluster-wide components that hold a credential.
var ClusterComponents = []string{ClusterPlacement, ClusterAccelerator, ClusterLiaison, ClusterObserver}

// Cluster-wide KV buckets.
const (
	ServerStateBucket     = "kubemoot_server_state"
	ModelDemandBucket     = "kubemoot_model_demand"
	PlacementLeaderBucket = "kubemoot_placement_leader"
	LiaisonTokensBucket   = "kubemoot_liaison_tokens"
	LiaisonDoorBucket     = "kubemoot_liaison_door"
	LiaisonAccountsBucket = "kubemoot_liaison_accounts"
)

// LiaisonBuckets are the buckets the crew liaison keeps its state in: the door's single-use marks, a person's
// connected accounts and the token store. The liaison names them "kubemoot_liaison_<purpose>".
var LiaisonBuckets = []string{LiaisonTokensBucket, LiaisonDoorBucket, LiaisonAccountsBucket}

// ClusterInboxPrefix is the reply prefix of a cluster-wide component.
func ClusterInboxPrefix(component string) string { return "_INBOX.cluster." + component }

// ClusterPermissions is what a cluster-wide component needs in the KUBEMOOT account.
func ClusterPermissions(component string) Permissions {
	inbox := ClusterInboxPrefix(component) + ".>"
	var pub []string
	switch component {
	case ClusterPlacement:
		for _, b := range []string{bus.ServerTicketsBucket, ModelDemandBucket, bus.PerformanceBucket,
			bus.QualityBucket, bus.CalibrationBucket, PlacementLeaderBucket, ServerStateBucket} {
			pub = append(pub, kvWatchWrite(b)...)
		}
		// The service wakes a sleeping model by asking the operator on kubemoot.server.model.<server>.
		pub = append(pub, bus.ModelLifecycleSubjectPrefix+"*")
		// The leader sweeps the ticket bucket's removal markers (KeyValue purgeDeletes purges the stream).
		pub = append(pub, "$JS.API.STREAM.PURGE.KV_"+bus.ServerTicketsBucket)
	case ClusterAccelerator:
		for _, b := range []string{bus.ServerTicketsBucket, bus.PerformanceBucket, ServerStateBucket, bus.CalibrationBucket} {
			pub = append(pub, kvWatchWrite(b)...)
		}
		// The accelerator MCP server asks the operator to make a model ready or to release it.
		pub = append(pub, bus.ModelLifecycleSubjectPrefix+"*")
	case ClusterLiaison:
		for _, b := range LiaisonBuckets {
			pub = append(pub, kvWatchWrite(b)...)
		}
	case ClusterObserver:
		return Permissions{Publish: []string{inbox}, Subscribe: []string{"from.>", inbox}}
	default:
		return Permissions{}
	}
	return Permissions{Publish: dedupe(pub), Subscribe: []string{inbox}}
}

func kvWatchWrite(bucket string) []string { return append(kvWatch(bucket), kvWrite(bucket)...) }
