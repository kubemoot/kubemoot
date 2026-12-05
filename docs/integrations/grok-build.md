---
title: Grok Build
weight: 70
description: Add the crew liaison to Grok Build, run a headless question against a crew, and keep the model inside your cluster.
---

Grok Build is an open-source coding agent for the terminal (the `grok` command, Apache-2.0).
It is an MCP client, so the crew liaison is one more server in its configuration. See
[The Crew Liaison](../crew-liaison/) for what the tools do and why the answer comes by ticket,
[Signing in](../signing-in/) for what the liaison expects in a request, and
[the shared limits](/docs/integrations/#limits-that-apply-to-every-app) (follow-ups start a new
conversation; the time zone travels only if passed).

This page was written and tested against Grok Build 1.0.104 on Linux x86_64. Install it with
the vendor's script, or pin the version the same way:

```bash
curl -fsSL https://x.ai/cli/install.sh | bash -s 1.0.104
```

## Try it against any cluster you can reach

Port-forward the liaison's Service and add it as a server over Streamable HTTP:

```bash
kubectl -n kubemoot port-forward svc/<release>-liaison 18080:80
grok mcp add --transport http kubemoot http://localhost:18080/mcp
grok mcp doctor kubemoot
```

`grok mcp doctor` starts the server, runs the MCP handshake and lists the tools it found, so
it is the quickest way to tell a wrong URL or token from a model problem. Start `grok` and ask
in plain language:

> Ask the homelab-pilot crew which nodes have a GPU.

Grok Build reaches an MCP server's tools through two built-in tools, `search_tool` and
`use_tool`, and names them `<server>__<tool>`, so the liaison's tools are
`kubemoot__list_crews`, `kubemoot__ask` and `kubemoot__get_answer`.

## Keep it in `config.toml`

`grok mcp add` writes to `~/.grok/config.toml`. The same server written by hand:

```toml
[mcp_servers.kubemoot]
url = "http://localhost:18080/mcp"
enabled = true
```

Add `--scope project` to `grok mcp add` to write `.grok/config.toml` in the current directory
instead, so a team can commit it. Header values are stored as written, so in a committed file
refer to a secret by name rather than pasting it. Grok Build expands `${VAR}` in a server's
`url` and `headers`:

```toml
[mcp_servers.kubemoot]
url = "https://moot.example.org/mcp"
headers = { "Authorization" = "Bearer ${KUBEMOOT_LIAISON_TOKEN}" }
```

## Through a public route

With `liaison.expose` on and a hostname routed to the cluster, send the header the liaison
expects ([Signing in](../signing-in/)):

```bash
grok mcp add --transport http kubemoot https://moot.example.org/mcp \
  --header "Authorization: Bearer <token>"
```

Behind Cloudflare Access, send the service token headers instead (`--header` repeats):

```bash
grok mcp add --transport http kubemoot https://moot.example.org/mcp \
  --header "CF-Access-Client-Id: <id>" \
  --header "CF-Access-Client-Secret: <secret>"
```

For a token that is rotated on disk, a server can instead name a file with
`bearer_token_file = "~/.config/kubemoot/token"`; Grok Build reads it on every request.

## From a script

`grok -p` runs one prompt and exits. A headless run cannot ask you to approve a tool, so it
needs a rule that allows the liaison's tools, and `--tools` keeps its own built-in tools to
the one you name (the two MCP tools always remain). `--output-format streaming-json` prints
one JSON event per line, so a script can see which tools were called:

```bash
grok -p "Use the kubemoot tools. Call list_crews, then ask the homelab-pilot crew which nodes have a GPU. A crew takes minutes, so ask returns a ticket: call get_answer with it until its status is answered. Then name the crew and give its answer." \
  --tools read_file --allow "MCPTool(kubemoot__*)" --max-turns 60 \
  --output-format streaming-json
```

Without the `--allow` rule the run ends with "a headless run cannot ask for approval" and no
call is made. `--max-turns` bounds the agent's loop and has to cover every poll.

### How the ticket polling behaves

Each `kubemoot__get_answer` call returns within 45 seconds, answered or still pending, so no
single call runs long enough to hit a client timeout (Grok Build's per-call default is 6000
seconds, set per server with `tool_timeout_sec`). The model has to call `get_answer` again for as
long as the status is `pending`; the prompt above says so. In the stream, a finished liaison call is a
`tool_call_update` whose `rawOutput` names the server and the tool:

```json
{"type":"tool_call_update","status":"completed","rawOutput":{"type":"MCP","tool_name":"get_answer","server_name":"kubemoot","output":{"OkayOutput":"{\"status\": \"answered\", \"answer\": \"...\"}"}}}
```

and the agent's reply arrives as `text` events, ending with an `end` event. A model that
stops polling while the ticket is `pending` ends its turn with no answer: the liaison did not
fail, the model gave up early. A `--max-turns` that is too small ends the run the same way.

## Keep it local: a model inside your cluster

Grok Build's default models are hosted by xAI, and signing in sends your prompts there. To
keep the conversation in your cluster, give it a model of your own. Any server that speaks the
OpenAI Chat Completions API works, such as the vLLM server a Kubemoot `ModelServer` runs, and
Grok Build takes it from a `[model.<id>]` section:

```toml
[models]
default = "cluster"

[model.cluster]
model = "<the model id the server lists at /v1/models>"
base_url = "http://<service>.<namespace>:8000/v1"
name = "Cluster model"
api_key = "unused"
context_window = 32768

# Everything below keeps Grok Build from calling xAI. Set every line.
[features]
telemetry = false
feedback = false
remote_fetch = false

[cli]
auto_update = false

[telemetry]
mixpanel_enabled = false
trace_upload = false
```

Set `remote_fetch = false` and the other switches above to keep everything in the cluster; a model
of your own does not turn them off. The next section says what each one does and what a run showed.

`api_backend` defaults to `chat_completions`. Two details matter:

- **The key is a placeholder.** Without an `api_key` (or an `env_key`) on the model, Grok Build
  reports "Not signed in" and does not start, whatever the server needs. A placeholder satisfies
  it. It is sent to your server as `Authorization: Bearer unused`; the server ignores it. If your
  server does check a key, put the real one in `env_key`, naming an environment variable, so it
  stays out of the file. No xAI key and no login are involved either way.
- **Set `context_window`.** A model you define gets 200,000 tokens unless you say otherwise, and
  the value is what tells Grok Build when to compact the conversation.

The model has to call tools well. A small model may never reach the liaison: in one trial a
1.5 billion parameter model called a tool named `write` that does not exist, and the run ended
without touching the liaison. That is a model problem, not a configuration one; `grok mcp doctor`
passing says the liaison side is right.

### What Grok Build sends to xAI, and how to turn it off

This is what the project's documentation says, and what a run on 1.0.104 showed with only the
local model configured (no login, no xAI key, on Linux).

What the documentation lists as separate switches, each in `~/.grok/config.toml`:

| Setting | What it governs | Turn it off with |
|---|---|---|
| `[features] telemetry` | product analytics | `telemetry = false`, or `GROK_TELEMETRY_ENABLED=0` |
| `[telemetry] trace_upload` | session traces | `trace_upload = false` |
| `[telemetry] mixpanel_enabled` | the Mixpanel part of analytics | `mixpanel_enabled = false` |
| `[features] feedback` | the `/feedback` command, sent to xAI | `feedback = false` |
| `[features] remote_fetch` | online model-catalog and asset fetches | `remote_fetch = false` |
| `[cli] auto_update` | the update check on launch | `auto_update = false`, or `--no-auto-update` |

Grok Build can also stream usage data to a collector you run (external OpenTelemetry). The
documentation says it is off by default and needs a master switch plus an exporter, so leave
`GROK_EXTERNAL_OTEL` unset.

The example above already holds all of them.

What a run showed, with `RUST_LOG=debug GROK_LOG_FILE=<file>` (the log names every URL it
uses) and `strace -e trace=connect` (the network peers):

- With the settings above, the debug log of a headless question over the liaison named only the model
  server and the liaison, and a trace of the process's connections (on a run with the model alone)
  showed the model server as its one peer. The first request to your model is not the question: Grok Build also sends a short request to the same model to write
  a session title, and the full conversation, tool results included, goes to the model's `base_url`
  and nowhere else.
- With nothing switched off, the same run logged `telemetry=false (default)`,
  `trace_upload=false (default)` and `feedback=true (default)`, and tried to fetch the model
  catalog from `cli-chat-proxy.grok.com`. That fetch was refused for lack of credentials, so it
  carried none; `remote_fetch = false` removes the attempt. Set the switches yourself rather than
  rely on a default.
- **A signed-in xAI account was not tested.** Every run had no login and no xAI key. What Grok Build
  sends when you are signed in, and whether these switches cover it, is not shown here. For
  everything to stay in the cluster, do not run `grok login` and do not set `XAI_API_KEY`.
- The liaison's `Authorization` header reached the liaison and no other server.

Grok Build keeps its sessions, logs and the login (if any) under `~/.grok` (`GROK_HOME` moves it).
Point `GROK_HOME` at a throwaway directory for a CI run, as the test below does.

## The end to end test

Kubemoot's own pipeline runs this path with a real Grok Build. `test/e2e/grok-build.sh` is a long
test, run only by the Staging workflow (the `grok-build` job, with the crew smoke test, because it needs a live crew). It skips with a notice and a step summary when the liaison token secret is not set. It installs Grok Build 1.0.104,
checking the downloaded binary against a pinned sha256 because Grok Build publishes no checksum
file, writes an isolated `GROK_HOME` like the one above with a model server in the cluster, adds the
liaison, and runs one `grok -p` question to a crew that is Ready. It asserts on the stream:
`list_crews` or `ask`, then `get_answer` until the ticket settled, and a final answer that is
not empty and names the crew. An `ask` that returns the settled answer itself counts as settled; a progress
message never does, because the test reads the liaison's status and answer field, not wording. It does not judge what the answer says. It fails when Grok Build
cannot reach the liaison or never calls `get_answer`. Use it as the pattern for testing another
client of the liaison.

## Limits

The shared limits on [the integrations page](/docs/integrations/#limits-that-apply-to-every-app)
apply. Beyond them, Grok Build's own model decides when to call `ask` and `get_answer`, so the
quality of a run follows the quality of the model you give it.
