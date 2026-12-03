/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package netpol

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Dest is one destination a workload is always allowed to reach, derived from a URL the
// operator already hands the workload (the bus, a model server, the placement service).
// Exactly one of Namespace, SameNamespace, Host, and CIDR is set.
type Dest struct {
	// Namespace is the namespace of a cluster Service.
	Namespace string
	// SameNamespace selects pods of the workload's own namespace by PodLabels.
	SameNamespace bool
	// PodLabels narrow a Namespace or SameNamespace destination to pods with these labels.
	PodLabels map[string]string
	// Host is a DNS name outside the cluster.
	Host string
	// CIDR is an address outside the cluster, as a /32 or /128.
	CIDR string
	// Port is the TCP port.
	Port int32
}

// DiscussionGatewayLeaseDest is the lease port of the Moot's door when it keeps people's tokens, in the
// workload's own namespace: the pods DiscussionGatewayLeaseIngress admits the tool gateway to, and only
// those that carry LabelCredentialLease.
func DiscussionGatewayLeaseDest() Dest {
	labels, _ := doorPods()
	labels[LabelCredentialLease] = CredentialLeaseValue
	return Dest{SameNamespace: true, PodLabels: labels, Port: DiscussionGatewayLeasePort}
}

// MootStoreDest is the port of a Moot's store, in the workload's own namespace: the pods the namespace's
// agents and door call to keep and read memory.
func MootStoreDest(port int32) Dest {
	return Dest{SameNamespace: true, PodLabels: map[string]string{labelComponent: ComponentMootStore}, Port: port}
}

// labelSvc is the third label of a cluster Service name.
const labelSvc = "svc"

// schemePorts are the ports a URL without one uses.
var schemePorts = map[string]int32{
	"http": 80, "ws": 80, "https": 443, "wss": 443, "nats": 4222, "tls": 4222,
	"redis": 6379, "rediss": 6379, "postgres": 5432, "postgresql": 5432,
}

// DestsFromURL derives the destinations of a URL, or of a comma separated list of URLs.
// A host of the form name.namespace, name.namespace.svc, or name.namespace.svc.<domain>
// is a cluster Service, and a host of one label is a Service in the workload's own
// namespace. Every other name is outside the cluster. A URL that does not parse, names no host, or has neither a port
// nor a scheme with a default port yields nothing.
func DestsFromURL(raw string) []Dest {
	items := splitList(raw)
	out := make([]Dest, 0, len(items))
	for _, item := range items {
		out = append(out, destsFromOne(item)...)
	}
	return out
}

func destsFromOne(raw string) []Dest {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	port, ok := urlPort(u)
	if !ok {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		return []Dest{{CIDR: AddrCIDR(host), Port: port}}
	}
	labels := strings.Split(host, ".")
	switch {
	case len(labels) == 1:
		return []Dest{{SameNamespace: true, Port: port}}
	case len(labels) == 2 || labels[2] == labelSvc:
		return []Dest{{Namespace: labels[1], Port: port}}
	}
	return []Dest{{Host: host, Port: port}}
}

// ServiceRef is a cluster Service named by a URL host.
type ServiceRef struct {
	Namespace string
	Name      string
	Port      int32
}

// ServiceFromURL reads the cluster Service a URL names: a host of the form
// name.namespace, name.namespace.svc, or name.namespace.svc.<domain>, or a single label,
// which is a Service in defaultNamespace. It reports false for a URL that names an
// address or a host outside the cluster, or that has no usable port.
func ServiceFromURL(raw, defaultNamespace string) (ServiceRef, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil {
		return ServiceRef{}, false
	}
	port, ok := urlPort(u)
	if !ok {
		return ServiceRef{}, false
	}
	labels := strings.Split(strings.ToLower(u.Hostname()), ".")
	switch {
	case len(labels) == 1:
		return ServiceRef{Namespace: defaultNamespace, Name: labels[0], Port: port}, true
	case len(labels) == 2 || labels[2] == labelSvc:
		return ServiceRef{Namespace: labels[1], Name: labels[0], Port: port}, true
	}
	return ServiceRef{}, false
}

func urlPort(u *url.URL) (int32, bool) {
	if p := u.Port(); p != "" {
		n, err := strconv.ParseInt(p, 10, 32)
		return int32(n), err == nil && n > 0 && n <= 65535
	}
	p, ok := schemePorts[u.Scheme]
	return p, ok
}

// AddrCIDR writes an address as a /32, or a /128 for IPv6. An unparsable address comes
// back with a /32, which the API server then rejects.
func AddrCIDR(addr string) string {
	ip := net.ParseIP(addr)
	if ip == nil {
		return addr + "/32"
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String() + "/32"
	}
	return ip.String() + "/128"
}

// ExternalEndpoint is where an external tool server's URL points: a Service inside the
// cluster, or a destination outside it.
type ExternalEndpoint struct {
	// Service is set when the host names a Service in the cluster.
	Service *ServiceRef
	// Dest is set otherwise: a host name or an address, with the URL's port.
	Dest Dest
	// MaybeService is set with Dest when the host has two labels, name.namespace: it is a
	// Service in the cluster when that Service exists, and the host Dest otherwise. A caller
	// resolves MaybeService before it uses Dest.
	MaybeService *ServiceRef
}

// ParseExternalEndpoint reads an external tool server's URL. It must be an http or https
// URL with a host name or address and a port that is the URL's own or the scheme's default
// (80 or 443). A host is a cluster Service when it is a single label (a Service in
// defaultNamespace) or has the form name.namespace.svc or name.namespace.svc.<domain>;
// a name with two labels such as example.com or x.kube-system is a host outside the
// cluster unless the caller finds a Service of that name (see MaybeService); every other
// name is a host outside the cluster. A trailing dot and letter case are dropped.
func ParseExternalEndpoint(raw, defaultNamespace string) (ExternalEndpoint, error) {
	if u, err := url.Parse(raw); err == nil && u.Scheme != "http" && u.Scheme != "https" {
		return ExternalEndpoint{}, fmt.Errorf("%q must be an http or https URL", raw)
	}
	return ParseEndpoint(raw, defaultNamespace)
}

// ParseEndpoint reads a URL of any scheme the way ParseExternalEndpoint does: the same host
// rule, so a name with two labels is a host outside the cluster. The port is the URL's own
// or the scheme's default (http, https, ws, wss, nats, tls, redis, rediss, postgres,
// postgresql); a URL whose port cannot be determined is an error.
func ParseEndpoint(raw, defaultNamespace string) (ExternalEndpoint, error) {
	host, port, err := hostPort(raw)
	if err != nil {
		return ExternalEndpoint{}, err
	}
	return classifyHost(host, defaultNamespace, port), nil
}

// classifyHost is the one host rule of the gateway's endpoints: an address is a /32 (/128),
// a single label is a Service in defaultNamespace, name.namespace.svc[.domain] is a Service
// in namespace, and every other name is a host outside the cluster.
func classifyHost(host, defaultNamespace string, port int32) ExternalEndpoint {
	if net.ParseIP(host) != nil {
		return ExternalEndpoint{Dest: Dest{CIDR: AddrCIDR(host), Port: port}}
	}
	labels := strings.Split(host, ".")
	switch {
	case len(labels) == 1:
		return ExternalEndpoint{Service: &ServiceRef{Namespace: defaultNamespace, Name: labels[0], Port: port}}
	case len(labels) >= 3 && labels[2] == labelSvc:
		return ExternalEndpoint{Service: &ServiceRef{Namespace: labels[1], Name: labels[0], Port: port}}
	case len(labels) == 2:
		return ExternalEndpoint{Dest: Dest{Host: host, Port: port},
			MaybeService: &ServiceRef{Namespace: labels[1], Name: labels[0], Port: port}}
	}
	return ExternalEndpoint{Dest: Dest{Host: host, Port: port}}
}

// hostPort returns the lower case host of a URL without a trailing dot, and its port.
func hostPort(raw string) (string, int32, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a URL", raw)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || (net.ParseIP(host) == nil && !hostNameRE.MatchString(host)) {
		return "", 0, fmt.Errorf("%q has no usable host name", raw)
	}
	port, ok := urlPort(u)
	if !ok {
		return "", 0, fmt.Errorf("%q has no usable port", raw)
	}
	return host, port, nil
}

// IsLoopbackURL reports whether a URL names the caller's own pod: localhost or a loopback
// address. It reads the host as hostPort does, so letter case and a trailing dot are dropped.
func IsLoopbackURL(raw string) bool {
	host, _, err := hostPort(raw)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

var hostNameRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// Port is the endpoint's port, whether it names a Service or a destination.
func (e ExternalEndpoint) Port() int32 {
	if e.Service != nil {
		return e.Service.Port
	}
	return e.Dest.Port
}
