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
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
)

const (
	callerSubject = "system:serviceaccount:" + authzNS + ":" + authzAccount
	proxyLabelKey = "kubemoot.ai/tool-proxy"
)

// readyAuthzGateway is the test gateway once its tool authorization objects are applied.
func readyAuthzGateway() *kubemootv1alpha1.MCPGateway {
	gw := authzGatewayObject()
	gw.Status.Conditions = []metav1.Condition{{Type: ConditionToolAuthzReady, Status: metav1.ConditionTrue, Reason: reasonToolAuthzApplied}}
	return gw
}

func toolPortFrom(r *MCPGatewayReconciler, gw *kubemootv1alpha1.MCPGateway) []string {
	var out []string
	for _, peer := range r.buildAdminNetworkPolicy(gw).Spec.Ingress[0].From {
		switch {
		case peer.PodSelector != nil && peer.PodSelector.MatchLabels[proxyLabelKey] != "":
			out = append(out, "proxy:"+peer.PodSelector.MatchLabels[proxyLabelKey])
		case peer.PodSelector != nil && peer.NamespaceSelector == nil:
			out = append(out, "same-namespace")
		case peer.NamespaceSelector != nil:
			out = append(out, "namespace:"+peer.NamespaceSelector.MatchLabels[namespaceNameLabel])
		}
	}
	return out
}

func TestWithTheProxyOnTheToolPortAdmitsOnlyTheProxyAndTheOperator(t *testing.T) {
	r, _ := authzReconciler(t)
	r.NetPol = &NetPolicySync{Config: netpol.Config{OperatorNamespace: defaultOperatorNamespace}}
	gw := readyAuthzGateway()
	got := toolPortFrom(r, gw)
	want := []string{"proxy:" + authzGateway, "namespace:" + defaultOperatorNamespace}
	if !slices.Equal(got, want) {
		t.Errorf("tool port peers = %v, want %v", got, want)
	}
	if slices.Contains(got, "same-namespace") {
		t.Error("an agent's pod may call the gateway directly")
	}
}

func TestTheAdminPortRuleIsTheSameBehindTheProxy(t *testing.T) {
	r, _ := authzReconciler(t)
	off := &MCPGatewayReconciler{}
	gw := authzGatewayObject()
	got, want := r.buildAdminNetworkPolicy(gw).Spec.Ingress[1], off.buildAdminNetworkPolicy(gw).Spec.Ingress[1]
	if !reflect.DeepEqual(got, want) {
		t.Errorf("admin rule changed: %+v, was %+v", got, want)
	}
}

func TestWithTheFeatureOffTheToolPortAdmitsTheCrewAsBefore(t *testing.T) {
	r, _ := authzReconciler(t)
	r.ToolAuthz = nil
	got := toolPortFrom(r, readyAuthzGateway())
	if len(got) == 0 || got[0] != "same-namespace" {
		t.Errorf("tool port peers = %v", got)
	}
}

func TestAGatewayOfAnotherImplementationIsNotPutBehindTheProxy(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := authzGatewayObject()
	gw.Spec.Implementation = kubemootv1alpha1.ImplementationDocker
	if r.gatewayBehindProxy(gw) {
		t.Error("a gateway the proxy does not front was put behind it")
	}
}

func scopedDeployment(t *testing.T) *appsv1.Deployment {
	t.Helper()
	r, _ := authzReconciler(t)
	d := r.buildDeployment(readyAuthzGateway())
	r.applyCallerScope(readyAuthzGateway(), d)
	return d
}

func TestUntilToolAuthzIsReadyTheToolPortAndTheGatewayStayAsTheyWere(t *testing.T) {
	r, _ := authzReconciler(t)
	for name, status := range map[string]metav1.ConditionStatus{"no condition": "", "not ready": metav1.ConditionFalse} {
		t.Run(name, func(t *testing.T) {
			gw := authzGatewayObject()
			if status != "" {
				gw.Status.Conditions = []metav1.Condition{{Type: ConditionToolAuthzReady, Status: status, Reason: reasonProductMissing}}
			}
			if got := toolPortFrom(r, gw); len(got) == 0 || got[0] != "same-namespace" {
				t.Errorf("tool port peers = %v, want the crew first", got)
			}
			d := r.buildDeployment(gw)
			before := len(d.Spec.Template.Spec.Containers[0].Env)
			r.applyCallerScope(gw, d)
			if len(d.Spec.Template.Spec.Volumes) != 0 || len(d.Spec.Template.Spec.Containers[0].Env) != before {
				t.Error("the gateway trusts a caller header before a proxy is in front of it")
			}
		})
	}
}

func TestCallerScopeNamesTheHeaderAndTheListFile(t *testing.T) {
	env := map[string]string{}
	for _, e := range scopedDeployment(t).Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	if env[envCallersHeader] != gateway.CallerHeader || env[envCallersFile] != callersDir+"/"+callersKey {
		t.Errorf("env = %v", env)
	}
}

func TestCallerListIsAnOptionalReadOnlyConfigMapVolume(t *testing.T) {
	d := scopedDeployment(t)
	vols := d.Spec.Template.Spec.Volumes
	if len(vols) != 1 || vols[0].ConfigMap == nil || vols[0].ConfigMap.Name != authzGateway+"-callers" ||
		vols[0].ConfigMap.Optional == nil || !*vols[0].ConfigMap.Optional {
		t.Errorf("volumes = %+v", vols)
	}
	mounts := d.Spec.Template.Spec.Containers[0].VolumeMounts
	if len(mounts) != 1 || !mounts[0].ReadOnly || mounts[0].MountPath != callersDir {
		t.Errorf("mounts = %+v", mounts)
	}
}

func TestNoCallerScopeWithTheFeatureOff(t *testing.T) {
	r, _ := authzReconciler(t)
	r.ToolAuthz = nil
	d := r.buildDeployment(authzGatewayObject())
	before := len(d.Spec.Template.Spec.Containers[0].Env)
	r.applyCallerScope(authzGatewayObject(), d)
	if len(d.Spec.Template.Spec.Volumes) != 0 || len(d.Spec.Template.Spec.Containers[0].Env) != before {
		t.Error("the gateway trusts a caller header with no proxy in front of it")
	}
}

func listedCallers(t *testing.T, r *MCPGatewayReconciler) gateway.CallerList {
	t.Helper()
	cm := &corev1.ConfigMap{}
	if err := r.Get(context.Background(), client.ObjectKey{Namespace: authzNS, Name: authzGateway + "-callers"}, cm); err != nil {
		t.Fatalf("the list of callers: %v", err)
	}
	var list gateway.CallerList
	if err := json.Unmarshal([]byte(cm.Data[callersKey]), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestTheCallerListHoldsEachCallersToolsAsServerAndTool(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAgent("a1", []string{toolEcho, serverOne + "/" + toolSum}, nil))
	syncOnce(t, r, *authzServerObject(serverOne, toolEcho, toolSum, "rm"))
	got := listedCallers(t, r).Callers[callerSubject]
	want := []gateway.CallerTool{{Server: serverOne, Tool: toolEcho}, {Server: serverOne, Tool: toolSum}}
	if !slices.Equal(got, want) {
		t.Errorf("tools = %v, want %v", got, want)
	}
}

func TestTheCallerListFollowsTheAgentsAndIsOwned(t *testing.T) {
	agent := authzAgent("a1", []string{toolEcho}, nil)
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), agent)
	server := *authzServerObject(serverOne, toolEcho)
	syncOnce(t, r, server)
	cm := &corev1.ConfigMap{}
	_ = r.Get(context.Background(), client.ObjectKey{Namespace: authzNS, Name: authzGateway + "-callers"}, cm)
	if !metav1.IsControlledBy(cm, authzGatewayObject()) || cm.Labels[labelToolAuthz] != authzGateway {
		t.Errorf("owners %v labels %v", cm.OwnerReferences, cm.Labels)
	}
	if err := r.Delete(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, r, server)
	if got := listedCallers(t, r).Callers; len(got) != 0 {
		t.Errorf("a removed agent's caller stayed in the list: %v", got)
	}
}

func TestAnUnchangedCallerListIsNotWrittenAgain(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAgent("a1", []string{toolEcho}, nil))
	server := *authzServerObject(serverOne, toolEcho)
	syncOnce(t, r, server)
	key := client.ObjectKey{Namespace: authzNS, Name: authzGateway + "-callers"}
	cm := &corev1.ConfigMap{}
	_ = r.Get(context.Background(), key, cm)
	before := cm.ResourceVersion
	syncOnce(t, r, server)
	_ = r.Get(context.Background(), key, cm)
	if cm.ResourceVersion != before {
		t.Errorf("rewritten: %s -> %s", before, cm.ResourceVersion)
	}
}

func TestTheInputNamesTheBackendTheToolsAndTheMetaTools(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAgent("a1", []string{toolEcho}, nil))
	gw := authzGatewayObject()
	gw.Spec.MetaTools = &kubemootv1alpha1.MetaToolsConfig{Enabled: true}
	in, err := r.buildAuthzInput(context.Background(), gw, []kubemootv1alpha1.MCPServer{*authzServerObject(serverOne, toolSum, toolEcho)})
	if err != nil {
		t.Fatal(err)
	}
	if in.Backend.Host != authzGateway+"."+authzNS+".svc.cluster.local" || in.Backend.Port != 8080 || in.Backend.Transport != gateway.TransportStreamableHTTP {
		t.Errorf("backend = %+v", in.Backend)
	}
	if !slices.Equal(in.Servers[0].Tools, []string{toolEcho, toolSum}) {
		t.Errorf("tools = %v", in.Servers[0].Tools)
	}
	if !slices.Equal(in.MetaTools, []string{"search_tools", "load_tools"}) {
		t.Errorf("meta-tools = %v", in.MetaTools)
	}
}

func TestMetaToolsAreNotNamedWhenTheGatewayDoesNotEnableThem(t *testing.T) {
	gw := authzGatewayObject()
	if got := metaToolNames(gw); got != nil {
		t.Errorf("got %v", got)
	}
	gw.Spec.MetaTools = &kubemootv1alpha1.MetaToolsConfig{Enabled: false}
	if got := metaToolNames(gw); got != nil {
		t.Errorf("got %v", got)
	}
}

func TestAServerThatIsNotReadyOffersNoTools(t *testing.T) {
	s := authzServerObject(serverOne, toolEcho)
	s.Status.Ready = false
	if got := offeredTools(s); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	s.Status.Ready = true
	s.Status.Tools = append(s.Status.Tools, kubemootv1alpha1.MCPTool{Name: `bad"name`})
	if got := offeredTools(s); !slices.Equal(got, []string{toolEcho}) {
		t.Errorf("a name a rule cannot hold was offered: %v", got)
	}
}
