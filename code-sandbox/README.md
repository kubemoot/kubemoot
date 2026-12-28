# code-sandbox

An MCP server, over stdio or Streamable HTTP, that runs short programs for an agent: the compute tooler
writes Python or bash, the sandbox runs it, and the agent gets stdout, stderr,
and the exit code back. Counting, sorting, and arithmetic come from running
code, not from the model reading a list.

The pod is the sandbox. It holds no credentials, its egress NetworkPolicy
limits what it reaches, and the workspace-access materializer sidecar stages the data
a program reads under `/kubemoot/workspace`.

## Why a sandbox

The concepts page, [Code sandbox](https://kubemoot.org/docs/concepts/code-sandbox/),
explains the why, the compute contract, and how to run the pod under a sandboxed
runtime with `spec.runtimeClassName`. This README is the component reference.

Language models are unreliable at counting, summing, sorting, and filtering,
especially small local models reading long lists. Asked how many pods are
running in each namespace over a long listing, a model gives a confident,
plausible, often wrong number.

In a crew, that work goes to the compute agent. Another agent gathers the raw
data into the crew's artifact store; the compute agent writes a short Python or
bash program that reads it from `/kubemoot/workspace` and computes the answer; the
sandbox runs it and returns the exact output; the compute agent reports that
result, and the coordinator uses it. The runtime enforces the contract: the
compute agent may not state a number that did not come from running code.

Because it runs model-written code, the sandbox is locked down: no credentials
and no Kubernetes access, since it only computes over data already handed to
it, and no network beyond what the crew's network policy allows its
artifact-staging sidecar. See "How a program runs" below for how each run is
kept short-lived and contained. The pod itself is the sandbox, so a bad program
can at worst waste that pod's CPU until the time limit ends it.

The models decide what to compute; the sandbox makes the numbers real.

## Tools

| tool | input | result |
|------|-------|--------|
| `execute_code` | `language` (`python` or `bash`), `code`, optional `filename`, optional `inputs` | stdout, stderr, exit code, execution time |
| `validate_code` | same | whether the syntax is valid, and the errors if not |

The `execute_code` description tells the model that a program cannot fetch data,
so the model looks to other agents for it, and that it can read a stored result of its discussion in full by key.

### Inputs: a stored result by key

`inputs` lists keys of the calling discussion's stored results, `{agent}/{nnn}-{tool}` as the discussion's list of
stored results shows them. Each becomes the file `./inputs/{agent}/{nnn}-{tool}`, a copy of the whole result, so a
program counts over every row. The discussion comes from the call's `_meta.workspacePrefix`
(`{namespace}/{crew}/{thread}/`, set by the agent runtime and relayed by the gateway), never from the key. A key of
another discussion, an unknown key, a pattern, more than 32 keys, or any key on a call with no discussion is refused
before the program runs (`internal/inputs`). Its prefix rules are the gateway's and workspace-access's, checked against one shared file of vectors, `test/fixtures/workspace-prefix-vectors.json`, that all three run.

### What a program sees of the workspace

The workspace volume holds every discussion's results. A program sees `/kubemoot/workspace` and the old
`/artifacts` as the calling discussion's folder, read-only, or an empty directory for a call with no
discussion. Three settings decide how:

- **A second container** (`spec.isolatedExecution` on the MCPServer). The same binary runs as
  `code-sandbox runner` in a container that mounts none of the server's volumes. For each call the server
  sends it the program, the inputs and a copy of the view over loopback (`internal/split`), with a key only
  the two containers have. The server takes an MCP call only with a bearer the runner never has
  (`SANDBOX_CALLER_KEY`). The runner runs one program at a time (up to 8 calls wait, 30 seconds), ends
  every process the program started and wipes the writable directories before the next one. A view is at most
  256 MiB and 20000 entries; links and special files are not copied. It needs no user namespaces.
- **User and mount namespaces** (the server alone, `internal/confine`, through a re-executed copy of this
  binary). No capabilities remain, so no mount can be undone, and the program runs in its own pid namespace
  with a fresh `/proc`. A host that refuses the `/proc` mount keeps the old one, where the kernel's ptrace
  rules deny every entry of a process in another user namespace; the server logs that once, and
  `SANDBOX_REQUIRE_PROC=1` makes it a failure instead. The discussion's folder is opened by the helper
  itself, one component at a time without following a link. This needs user namespaces and mounts, which the
  `RuntimeDefault` seccomp profile blocks on many runtimes.
- **`SANDBOX_CONFINEMENT=off`**: neither. A program reads every discussion's files and the server's
  environment, and there is no isolation between concurrent runs.

There is no fallback from one to a weaker one: if the configured way cannot start, every `execute_code` call
fails with an error that names the cause. A helper failure is a tool error, never a program exit code. The
server opens an input once, never through a link, takes regular files only, and caps one input at 64 MiB and
all inputs of a call at 256 MiB. The private temporary directory is a tmpfs of `SANDBOX_TMP_SIZE` (default
`256m`) that counts against the pod's memory limit. At startup only, the server refuses to start when a
volume whose mount path is named `workspace` or `artifacts` is mounted somewhere it does not hide (it finds
volumes by that name, not by content): list the path in `SANDBOX_WORKSPACE_DIRS` or set `WORKSPACE_DIR`.

## How a program runs

- In a new temporary directory, which is also its `HOME`, removed afterwards.
- With no stdin: a read returns end of input at once, so a program that expects
  piped data fails fast instead of waiting. Data goes in the code or in a file
  named in `inputs`, or under `/kubemoot/workspace` (the calling discussion's files).
- In its own process group. At the time limit the whole group is killed, and
  anything a finished program left running in the background is killed too.
- With stdout and stderr each capped; the result says when output was cut.
- A program that fails is a normal result with its exit code; only an unknown
  language or a program that cannot start is a tool error.

The image is built with Paketo buildpacks (`image/`): the tested binary on Paketo Python 3.14
(`BP_CPYTHON_VERSION` in `image/buildpacks.env`) with `tini`. Sandboxed programs find Python with
the standard library only, bash, and GNU date with the zone database; `internal/runner/runtime_contract_test.go`
states that. The server runs under `tini -s`, which reaps the processes a killed program leaves
behind. The image's launcher starts it: leave the pod's `command` unset. A `stdio` server that the
bridge starts names the launcher, `/cnb/process/web`. The image runs as the run image's user,
1002:1001, from `/workspace`. The pod runs it as 1000:1000, the workspace-access materializer's user: the operator's strict security mode does, and in the default relaxed mode a crew pins it with `spec.securityContext` (`runAsUser: 1000`, `runAsGroup: 1000`), as the crews' charts do.

### What the image guarantees, and how it is checked

The Dockerfile proved `bash`, GNU `date` and the zone database inside the image at build time.
A buildpacks build has no such step, and this repository has no in-cluster smoke run of a built
image for any component, so the checks are in two parts:

- `internal/runner/runtime_contract_test.go` runs the contract commands (Python minor version,
  no packages beyond pip tooling, standard library modules, `TZ=Asia/Tokyo date -d ...` zone
  conversion and date arithmetic) on the CI runner, against the Python that `image/buildpacks.env`
  pins. It also checks the Procfile and that the CI workflow builds on the `run-base` run image.
- The `run-base` image (Paketo Ubuntu Noble run, pinned by digest in kubemoot/release-actions)
  supplies bash, GNU coreutils (`date`), `tzdata` with the zone database, `ca-certificates` and
  OpenSSL. Its package list at the pinned digest was read to confirm this. A new `run-base`
  digest that drops one of these would not fail a test before the first run of an image built
  on it; the crew's tool smoke (`smokeInputs`) lists the tools but does not assert output.

The Python interpreter and tini come from the buildpacks, not from the run image: the Paketo
`cpython` buildpack installs Python, and `BP_LAUNCH_WITH_TINI=true` makes the Python start
buildpack require the `tini` buildpack, which puts tini on `PATH` at launch. The Procfile's
process replaces the start buildpack's own `tini -g -- python` process, so tini wraps the server
once.

## Config (env)

| var | default | meaning |
|-----|---------|---------|
| `EXECUTION_TIMEOUT` | `30` | seconds a program may run |
| `MAX_OUTPUT_BYTES` | `65536` | cap on each of stdout and stderr |
| `SANDBOX_TMPDIR` | OS default | where run directories are created |
| `SANDBOX_CONFINEMENT` | on | `off` removes all isolation between discussions and runs, also on an MCPServer with `isolatedExecution` (one container then); use it only where the pod's workspace holds one discussion's data |
| `SANDBOX_RUNNER_ADDR`, `SANDBOX_RUNNER_KEY`, `SANDBOX_SCRATCH_DIRS` | set by the operator | the loopback address of the runner, the key of the channel, and the directories the runner empties between runs |
| `SANDBOX_CALLER_KEY` | set by the operator | the bearer a caller of `/mcp` presents, on a server with a runner; the server does not start with a runner and no key |
| `SANDBOX_REQUIRE_PROC` | unset | any value: refuse to run a program whose `/proc` cannot be replaced, instead of logging it once |
| `SANDBOX_TMP_SIZE` | `256m` | size of each run's private temporary directory (tmpfs, in memory) |
| `SANDBOX_WORKSPACE_DIRS` | empty | more workspace mount paths to hide, comma separated |
| `WORKSPACE_DIR` | `/kubemoot/workspace` | the workspace mount a program is kept out of (`ARTIFACT_DIR` is read too; `/artifacts` is always included) |
| `MCP_TRANSPORT` | `stdio` | `stdio` or `http`; any other value stops the server at start |
| `PORT` | `3000` | the listening port, in `http` mode only; a value that is not a number from 1 to 65535 stops the server at start |

## Reader mode

The same server and image, with `SANDBOX_MODE=reader`, let a bash program read the cluster with
`kubectl` and HTTP services with `curl` or `ht` (httpie-go, `ht GET <url> name==value`), and pipe the output through
`jq`, `grep`, `sort`, `uniq`, `wc` and `head` to return only what it needs. Compute mode (the default,
`SANDBOX_MODE` unset or `compute`) is unchanged: its tools, descriptions and program environment stay as
above, and its `execute_code` description still says there is no kubectl and no credentials.

- **Credential.** The pod's ServiceAccount token, found through the in-cluster environment. The crew
  chooses the account with the MCPServer's `spec.serviceAccountName`; it must be read-only and must have
  no access to Secrets. Reader mode never reads Secrets itself, and the sandbox cannot do more than the
  account may.
- **Isolation.** Unchanged: `runtimeClassName: gvisor`, non-root, resource limits, the execution timeout,
  and per-discussion workspace confinement.
- **Environment.** A program inherits `KUBERNETES_SERVICE_HOST`, `KUBERNETES_SERVICE_PORT`,
  `PROMETHEUS_URL` and the names in `SANDBOX_READER_ENV`, and nothing else of the server's.
- **Tools.** `kubectl` (k8s.io/kubectl), `jq` (gojq) and `ht` (httpie-go) are pinned in
  `tools/go.mod` and `tools/go.sum` (a separate module with `tool` directives); `curl` is the static musl
  build of stunnel/static-curl, pinned by the sha256 of each architecture's archive in `tools/curl.pin`
  and verified before it is extracted. `.github/scripts/build-sandbox-tools.sh` builds or fetches them and
  they are packaged under `reader-bin/`. Agents know `curl` best, and `ht` stays for HTTPie syntax. The
  egress NetworkPolicy, not the tool set, decides what a program can reach. The Kubernetes API's service proxy
  (`kubectl get --raw /api/v1/namespaces/<ns>/services/<svc>:<port>/proxy/...`) reaches a service through
  the API server when the account may `get` `services/proxy`.

| var | default | meaning |
|-----|---------|---------|
| `SANDBOX_MODE` | `compute` | `compute` or `reader`; any other value stops the server at start |
| `PROMETHEUS_URL` | unset | inherited by programs as `$PROMETHEUS_URL` (reader mode) |
| `SANDBOX_READER_ENV` | empty | comma separated names of more variables programs inherit (reader mode) |
| `SANDBOX_TOOLS_DIR` | `/workspace/reader-bin` | the tools directories, separated by a colon, the first winning; put first on `PATH` (reader mode) |

**Tools directories.** `SANDBOX_TOOLS_DIR` may name several directories, for example
`/toolbox/bin:/workspace/reader-bin`, where `/toolbox` is an image mounted with the MCPServer's
`spec.imageVolumes`. A toolbox image holds a `bin` directory of statically linked programs: it is mounted as
files, not run, so a program that needs shared libraries from its own image does not find them. At start the
server stops, naming the directory, when one is a relative path, is missing, holds no executable file, or is
hidden from programs (under `SANDBOX_TMPDIR` or a workspace directory).

**The description.** `internal/runner/tools.go` reads the executable files of those directories once at start,
sorted, each name once, keeping only names of letters, digits, dots, underscores and hyphens.
`internal/server` lists them in the `execute_code` description in reader mode, up to 40 names and then a count
of the rest.

Enable it on an MCPServer with `serviceAccountName` set to the read-only account and the environment
variables `MCP_TRANSPORT=http`, `SANDBOX_MODE=reader` and `PROMETHEUS_URL`; see the concepts page,
[Code sandbox](https://kubemoot.org/docs/concepts/code-sandbox/).

## Transports

| transport | how the server is reached | when to use it |
|-----------|---------------------------|----------------|
| `http` | MCP Streamable HTTP at `/mcp` on `PORT`; `/healthz` and `/readyz` answer 200 | Always, for new installs. Required under a sandboxed runtime such as gVisor. |
| `stdio` (default) | the operator's mcp-bridge sidecar talks to the server over named pipes | Existing deployments; nothing to change. |

Under a sandboxed runtime such as gVisor, a named pipe in an `emptyDir` shared between
containers is not visible across them, so the bridged stdio sandbox crash-loops. In `http`
mode there is no bridge and no pipe: the server listens itself.

For an MCPServer, set `transport: http`, `port` to the same value as `PORT`, and the
environment variable `MCP_TRANSPORT=http`. The operator then adds no bridge sidecar, creates a
Service on `port`, and registers `http://<name>.<namespace>:<port>` with the gateway, which
calls `/mcp`. Set `healthPath: /healthz` and `readinessPath: /readyz` for HTTP probes; without
them the operator probes the TCP port. The container then runs the image entrypoint (or the
MCPServer's `command`); the workspace-access sidecar and the `/kubemoot/workspace` volume work the same.

## Test

```bash
go test ./...
```

The tests run real `python3` and `bash`, so both must be on `PATH`.
