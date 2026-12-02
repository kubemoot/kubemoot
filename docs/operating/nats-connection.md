---
title: "Connecting to NATS with TLS and credentials"
description: "The options every Kubemoot component reads to reach NATS over TLS and with the credential the operator makes for it, and what each component covers."
weight: 6
---

Every Kubemoot component reads the same few names to reach NATS. TLS is off by default; the credentials are not set by hand at all: the operator signs one NATS account per namespace and a user for each component, and mounts each credential where its component reads it (see [The bus: one NATS account per namespace](../bus-accounts/)).

Kubemoot does not install NATS; you do, in operator mode, with the values `bus-init` prints. This page is the client side: the options a component reads, and what each covers.

## The options

Files are paths where a Secret is mounted.

| Name | Meaning |
|------|---------|
| `NATS_URL` | The server. A `tls://` URL turns TLS on. |
| `NATS_CA_FILE` | PEM bundle of the CA that signed the server certificate. Needed when the CA is not in the image's trust store. |
| `NATS_CLIENT_CERT_FILE`, `NATS_CLIENT_KEY_FILE` | Client certificate and key for mutual TLS. Set together. Java components need the key as PKCS#8 (`BEGIN PRIVATE KEY`). |
| `NATS_CREDS_FILE` | The component's `.creds` file (a user JWT and its seed), made and rotated by the operator. |
| `NATS_INBOX_PREFIX` | The reply prefix the component's user may subscribe to. Every component has its own. |

A client certificate without its key is refused when the component starts, naming the variables. A file that is missing or empty stops the component at startup naming its variable, not as a handshake error later. The Go and Java components also check that the CA bundle and the client certificate and key are PEM that loads; the dashboard reads them when it connects.

## TLS on the chart

The operator chart takes the TLS options as Secret names and passes them to its own pods and to the workloads the operator creates:

```yaml
nats:
  url: "tls://nats.nats.svc.cluster.local:4222"
  tls:
    caSecret: nats-ca          # Secret holding the CA bundle
    caKey: ca.crt              # the key in that Secret
    clientSecret: nats-client  # kubernetes.io/tls Secret (tls.crt, tls.key), for mutual TLS
```

Create the Secrets in the operator's namespace. The operator copies them into the namespace of every crew and gives them to the pods it creates there. Anyone who can read Secrets in a crew namespace can read them; give that access accordingly. The operator never overwrites a Secret of the same name it did not create. A pod reads the files when it starts, so restart the workloads after you rotate one.

The credential of a component is a different Secret, made by the operator for that component alone and mounted only into the containers that need it. A Moot Mesh sidecar gets its own; the harness container never sees it.

## What is covered

| Component | Reads the options | Notes |
|-----------|-------------------|-------|
| Operator | TLS | It signs its own credential, one per account it connects to. Also `ompi-export` and `coordinator-chaos`, from the same variables; `ompi-export --creds` still overrides the credential. |
| Discussion gateway | Yes | The crew's gateway user. |
| Agent sidecar | Yes | The agent's sidecar user. |
| Agent runtime (Java) | Yes | The agent's runtime user. |
| Placement service (Java) | Yes | The `nats.k.placement` Secret, a user of the `KUBEMOOT` account. |
| Accelerator MCP server | Yes | The chart marks it `kubemoot.ai/nats-connection: accelerator`. |
| Scheduling MCP server, workspace access | Yes | Name a profile and a crew in the annotations (see the bus page). |
| Fitness runner | Yes | The crew's fitness user. |
| Indexer (Java) | Yes | A read-only user of the one bucket a `natsKV` RAG source names. |
| Dashboard server | Yes | The `nats.k.observer` user, which reads the live feed. Not its NATS monitoring page request (see below). |
| MCP gateway, crew liaison (apart from its token store), query service | Do not dial NATS | Nothing to set. |
| `nats-mcp` (sinadarbouy/mcp-nats) | No | A third-party image the chart runs with `NATS_NO_AUTHENTICATION`. Against a NATS in operator mode, run it yourself with a credential from a `BusAccess`. |

The dashboard's NATS page also reads the server's HTTP monitoring port (8222) with a plain HTTP request. Protect that port with a NetworkPolicy; the page shows the monitoring fields as unavailable when it cannot reach it, and the rest of the page still works. Set `NATS_MONITOR_URL` to another address for it.

## When NATS is not up yet

The operator and the agent runtime retry their subscriptions, with backoff, until NATS answers. Starting them before NATS is ready (after a power loss, or while NATS waits for its volume) needs no restart afterward: model lifecycle requests, discussion subscriptions and the request queue come up as soon as the connection does. While a model call cannot reach the operator, a failed moot says so in its answer and names the cause, not only that no agent contributed.

## Tested behavior

The Go clients are tested against an in-process NATS server with TLS and authentication (a generated CA, a server certificate, a client certificate, and a `.creds` file under an operator and account), and the account model against a server in operator mode with the full resolver. The Java and TypeScript clients are tested against a real `nats-server` process started with TLS, client-certificate verification and a user. In each, a client with the options connects, and a client missing the CA, the client certificate or the credential is refused with an error that names the server. The Java and TypeScript server tests run when `NATS_SERVER_BIN` points at a `nats-server` binary and `openssl` is installed; otherwise they are skipped.

## Not covered

- Java components accept only PKCS#8 client keys. Convert an older key with `openssl pkcs8 -topk8 -nocrypt -in key.pem -out key.pkcs8.pem`, or have cert-manager issue it with `privateKey.encoding: PKCS8`.
- The CA bundle and client certificate come from a Secret for the workloads the operator creates; a ConfigMap is not copied across namespaces.
