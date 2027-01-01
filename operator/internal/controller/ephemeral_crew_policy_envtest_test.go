/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	k8syaml "sigs.k8s.io/yaml"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	policyRelease   = "kubemoot-operator"
	policyNamespace = "kubemoot"
	// policyOperator is the ServiceAccount the chart names as the only writer of an ephemeral crew.
	policyOperator = "system:serviceaccount:" + policyNamespace + ":kubemoot-operator"
	policyOther    = "alice"
	policyTemplate = "templates/ephemeral-crew-policy.yaml"
)

// The ValidatingAdmissionPolicy the chart renders is applied to a real API server (envtest serves
// admissionregistration.k8s.io/v1 policies from Kubernetes 1.30), and a request is made as the operator's
// ServiceAccount and as another user.
var _ = Describe("The ephemeral crew admission policy", func() {
	render := func() []client.Object {
		chart, err := filepath.Abs("../../chart/kubemoot-operator")
		Expect(err).NotTo(HaveOccurred())
		if _, err := exec.LookPath("helm"); err != nil {
			Skip("helm is not installed: the policy cannot be rendered")
		}
		_ = exec.Command("helm", "dependency", "build", chart).Run()
		var out, stderr bytes.Buffer
		cmd := exec.Command("helm", "template", policyRelease, chart, "--namespace", policyNamespace,
			"--api-versions", "admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy", "--show-only", policyTemplate)
		cmd.Stdout, cmd.Stderr = &out, &stderr
		Expect(cmd.Run()).To(Succeed(), stderr.String())
		var objs []client.Object
		for _, doc := range bytes.Split(out.Bytes(), []byte("\n---\n")) {
			if len(bytes.TrimSpace(doc)) == 0 {
				continue
			}
			var kind struct {
				Kind string `json:"kind"`
			}
			Expect(k8syaml.Unmarshal(doc, &kind)).To(Succeed())
			var obj client.Object = &admissionregistrationv1.ValidatingAdmissionPolicy{}
			if kind.Kind == "ValidatingAdmissionPolicyBinding" {
				obj = &admissionregistrationv1.ValidatingAdmissionPolicyBinding{}
			}
			Expect(k8syaml.Unmarshal(doc, obj)).To(Succeed())
			objs = append(objs, obj)
		}
		Expect(objs).To(HaveLen(2))
		return objs
	}

	as := func(user string) client.Client {
		impersonated := rest.CopyConfig(cfg)
		impersonated.Impersonate = rest.ImpersonationConfig{UserName: user, Groups: []string{"system:masters"}}
		c, err := client.New(impersonated, client.Options{Scheme: scheme.Scheme})
		Expect(err).NotTo(HaveOccurred())
		return c
	}

	crew := func(name string, ephemeral bool) *kubemootv1alpha1.Crew {
		c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: celNamespace}}
		if ephemeral {
			c.Spec.Purpose = "compare two quotes"
			c.Spec.Lifecycle = &kubemootv1alpha1.CrewLifecycle{Mode: kubemootv1alpha1.CrewLifecycleEphemeral}
		}
		return c
	}

	It("refuses an ephemeral crew from anyone but the operator, and leaves a standing crew alone", func() {
		objs := render()
		// Registered first, so it runs last: after the Crews, the binding and the policy are deleted. The
		// API server keeps enforcing a deleted policy for a while, and a later spec that creates an
		// ephemeral Crew would be refused, so wait until it no longer does.
		DeferCleanup(func() {
			Eventually(func() error {
				c := crew("policy-lifted-probe", true)
				err := k8sClient.Create(ctx, c)
				if err == nil {
					Expect(k8sClient.Delete(ctx, c)).To(Succeed())
				}
				return err
			}, 30*time.Second, 250*time.Millisecond).Should(Succeed())
		})
		for _, o := range objs {
			Expect(k8sClient.Create(ctx, o)).To(Succeed())
			DeferCleanup(func(o client.Object) { _ = k8sClient.Delete(ctx, o) }, o)
		}
		person, operator := as(policyOther), as(policyOperator)
		// The policy is compiled by the API server after it is stored: wait until it refuses.
		Eventually(func() error {
			c := crew("policy-probe", true)
			err := person.Create(ctx, c)
			if err == nil {
				_ = k8sClient.Delete(ctx, c)
			}
			return err
		}, 30*time.Second, 250*time.Millisecond).Should(MatchError(ContainSubstring("only the Kubemoot operator")))

		standing := crew("policy-standing", false)
		Expect(person.Create(ctx, standing)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, standing) })

		formed := crew("policy-formed", true)
		Expect(operator.Create(ctx, formed)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, formed) })

		// A change to the spec of an ephemeral crew is the operator's too; a label is not.
		changed := formed.DeepCopy()
		changed.Spec.Lifecycle.Parent = "someone"
		Expect(person.Update(ctx, changed)).NotTo(Succeed())
		labelled := formed.DeepCopy()
		labelled.Labels = map[string]string{"note": "kept"}
		Expect(person.Update(ctx, labelled)).To(Succeed())
	})
})
