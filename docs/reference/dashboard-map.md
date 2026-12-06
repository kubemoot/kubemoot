---
title: "The Dashboard Map"
description: "The map the operator chart publishes from a Kubemoot object to the path of its dashboard or panel: the kinds, the variables, how a UI builds a URL from a base address and a path, and what to show when no address is set."
weight: 25
---

## Overview

Kubemoot ships Grafana dashboards with the operator chart. The dashboard map tells a UI which dashboard, and which panel, shows the runtime data of the object a person is looking at, so CrewForge, the Kubemoot dashboard and kmctl all link to the same place and none of them draws a second copy of a chart.

The map holds paths only. The base address of the dashboard product is each UI's own setting, never part of the map, so the same map works behind a port-forward, an ingress or a hosted Grafana.

A Kubemoot UI follows the map's paths and nothing else. It does not call the dashboard product's API and draws no time-series chart of its own. The rule `dashboards-through-the-map` keeps this in the Kubemoot dashboard; see [Architecture rules](../../community/architecture-rules/).

## Where the map is

The operator chart renders a ConfigMap named `kubemoot-dashboard-map` in the operator's namespace, labelled `kubemoot.ai/dashboard-map: "true"`, with one key, `map.json`. It is rendered with the dashboards (`grafana.dashboards.enabled`, on by default) and is absent when they are off.

```
kubectl get configmap -n <operator namespace> -l kubemoot.ai/dashboard-map=true \
  -o jsonpath='{.items[0].data.map\.json}'
```

The JSON Schema of the map is `operator/chart/kubemoot-operator/dashboard-map/map.schema.json` in the Kubemoot repository.

## The format

```json
{
  "version": 1,
  "adapter": "grafana",
  "entries": [
    {
      "kind": "Agent",
      "dashboard": "kubemoot-discussions",
      "panel": 11,
      "path": "/d/kubemoot-discussions/kubemoot-discussions?viewPanel=11&var-namespace={namespace}&var-crew={crew}&var-agent={agent}",
      "variables": ["namespace", "crew", "agent"]
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `version` | The format version, `1`. |
| `adapter` | The dashboard product the paths are written for: `grafana`. A second adapter is a second set of paths, not a different format. |
| `kind` | The kind of object: `Moot`, `Crew`, `Agent`, `MCPServer`, `ModelServer` or `Pod`. |
| `dashboard` | The uid of a dashboard the chart ships. |
| `panel` | The id of a panel of that dashboard. Omitted when the entry is the whole dashboard. |
| `path` | A path and query, starting with `/`. Each `{name}` is a placeholder for a variable. |
| `variables` | The placeholders the path holds. |

A kind can have several entries, in order. The first is the default view of the kind. The others are the same object seen through another dashboard or one panel.

## The variables

| Variable | The value | Dashboard variable |
|---|---|---|
| `namespace` | The namespace of the Moot (a Moot owns one namespace) | `var-namespace` |
| `crew` | The Crew name | `var-crew` |
| `agent` | The Agent name | `var-agent` |
| `pod` | The pod name | `var-pod` |
| `server` | The ModelServer name | `var-server` |

The dashboards the chart ships carry fixed uids (`kubemoot-overview`, `kubemoot-discussions`, `kubemoot-retrieval`, `kubemoot-scheduler`) and stable panel ids, so a path written today still opens the same view after an upgrade. Which dashboard has which variable follows the labels the metrics carry: the retrieval dashboard has no namespace, crew, agent or pod variable because its panels read the vector store and the query services by RAGSource. No shipped dashboard shows MCP server metrics, so the map has no `MCPServer` entry yet. A UI shows the fallback below for a kind with no entry.

## Building a URL

1. Take the entry for the object's kind (the first one, or the one a person picks).
2. Replace each `{name}` in `path` with the URL-encoded value of that variable for the object on screen. A UI that does not know a variable leaves its `var-` pair out, and the dashboard shows All.
3. Join the result to the base address from the UI's own setting, without doubling the slash.
4. Optionally add a time range with `from` and `to`, which the dashboard product reads.

For `Agent` `planner` of Crew `ops` in the namespace `team-a`, with the base address `https://grafana.example.org`:

```
https://grafana.example.org/d/kubemoot-discussions/kubemoot-discussions?var-namespace=team-a&var-crew=ops&var-agent=planner
```

### Embedding a panel

A UI that shows a panel inside a frame uses the entry's `panel`. For the `grafana` adapter, `viewPanel=<id>` opens the panel full size on the dashboard page. To frame only the panel, swap `/d/` for `/d-solo/` and `viewPanel=<id>` for `panelId=<id>`. Grafana refuses to be framed unless `allow_embedding` is on, and the viewer needs a sign-in that works inside a frame (a `SameSite=None` session cookie over HTTPS, or anonymous read-only viewing for a local port-forward).

## When no address is set

With no dashboard address in the UI's setting, the UI does not guess one and does not draw its own chart. It shows a plain read-only view of the object (pods, containers, CPU and memory, restarts, events) so a cluster with no Grafana, such as a plain kind cluster, still works, and it says that a dashboard address would add the dashboards.
