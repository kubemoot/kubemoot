/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The Moot CRD in envtest: spec.peers is off by default, its limits are bounded, and a pair names two
// different crews.
var _ = Describe("Moot peers", func() {
	var counter int
	create := func(peers *kubemootv1alpha1.MootPeers) (*kubemootv1alpha1.Moot, error) {
		counter++
		m := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{
			Name: "peers-" + time.Now().Format("150405") + "-" + string(rune('a'+counter%26)) + string(rune('a'+counter/26%26))}}
		m.Spec.Peers = peers
		err := k8sClient.Create(ctx, m)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, m) })
		}
		return m, err
	}
	i32 := func(v int32) *int32 { return &v }
	call := func(from string, to ...string) kubemootv1alpha1.MootPeerCall { return peerCall(from, to...) }

	It("takes a Moot with no peers section and with an empty one, off", func() {
		m, err := create(nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(m.Spec.Peers).To(BeNil())
		m, err = create(&kubemootv1alpha1.MootPeers{})
		Expect(err).NotTo(HaveOccurred())
		Expect(m.Spec.Peers.Enabled).To(BeFalse())
	})

	It("takes enabled peers that list a pair, and limits at their bounds", func() {
		_, err := create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{call("chat", "coach")},
			MaxDepth: i32(5), MaxCallsPerThread: i32(16)})
		Expect(err).NotTo(HaveOccurred())
		_, err = create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{call("chat", "coach")},
			MaxDepth: i32(1), MaxCallsPerThread: i32(1)})
		Expect(err).NotTo(HaveOccurred())
	})

	It("refuses enabled peers that list no pair", func() {
		_, err := create(&kubemootv1alpha1.MootPeers{Enabled: true})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("at least one entry in calls"))
	})

	It("refuses a crew that calls itself", func() {
		_, err := create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{call("chat", "coach", "chat")}})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("does not call itself"))
	})

	It("refuses a limit outside its bounds", func() {
		for _, p := range []kubemootv1alpha1.MootPeers{
			{MaxDepth: i32(0)}, {MaxDepth: i32(6)}, {MaxCallsPerThread: i32(0)}, {MaxCallsPerThread: i32(17)},
		} {
			_, err := create(&p)
			Expect(err).To(HaveOccurred(), "%+v", p)
		}
	})

	It("refuses the same caller listed twice, a callee listed twice and a name that is a path", func() {
		_, err := create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{call("a", "b"), call("a", "c")}})
		Expect(err).To(HaveOccurred())
		_, err = create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{call("a", "b", "b")}})
		Expect(err).To(HaveOccurred())
		_, err = create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{call("a", "../b")}})
		Expect(err).To(HaveOccurred())
		_, err = create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{call("a", "")}})
		Expect(err).To(HaveOccurred())
		_, err = create(&kubemootv1alpha1.MootPeers{Enabled: true, Calls: []kubemootv1alpha1.MootPeerCall{{From: "a"}}})
		Expect(err).To(HaveOccurred())
	})
})
