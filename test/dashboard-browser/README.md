# Dashboard browser test

The dashboard's component tests run in jsdom: no layout, no live data. This suite runs the real dashboard in
Chromium (Playwright) against a real Kubemoot on kind, so it can catch what a person finds by looking: a card
that opens only from its title, a page that folds when its live data refreshes, a filter on the wrong page.

It is a medium test. The `browser` job of the Staging workflow runs it once per release wave; pull requests
never do.

```bash
bash test/dashboard-browser/run.sh                 # everything
bash test/dashboard-browser/run.sh -g "filters"     # the tests whose title matches
KEEP_CLUSTER=1 bash test/dashboard-browser/run.sh   # leave the cluster; the output says how to reach it
```

Needs kind, kubectl, helm, docker, go, python3, yq and npm (the Node of `dashboard/.nvmrc`). The run uses a
throwaway kubeconfig and never touches `~/.kube/config`. On a host that has none of Chromium's system libraries,
run `npx playwright install --with-deps chromium` in `dashboard/` once.

## What `run.sh` does

1. Makes a kind cluster, the operator image (a static Go binary) and the dashboard image (`npm run build`, packaged
   on the Node run image, pinned by digest), and loads both.
2. Installs NATS in operator mode and the operator chart with the dashboard on (`operator-values.yaml`, over
   `test/identity/operator-values.yaml`). The dashboard's origin is the address the browser uses, or its sign-in
   is refused as a cross-site request.
3. Applies `fixtures/`: a Moot (`browser`, which makes its namespace) with two crews, `alpha` (a coordinator and a
   guide) and `bravo` (a coordinator), prompt modules their agents name in `promptRefs`, and a ServiceAccount.
   There is no model server: the agents do not answer and no test asks a question.
4. Waits for state, never a clock: the Moot's namespace, each agent's `<agent>-policy` ConfigMap and Deployment,
   the dashboard Deployment and its port-forward.
5. Mints a one-hour token for `kubemoot-dashboard-user` (`kubectl create token`, the way `dashboards.sh` signs in)
   and runs Playwright. `e2e/global-setup.ts` signs in once through the sign-in page; each spec reuses the session.
6. Deletes the cluster and the scratch directory on exit.

The shared steps (`step`, `wait_until`, `build_go_image`, `install_operator`) are in `test/lib-kind.sh`, which
the identity and isolation tests use too.

## The tests (`dashboard/e2e/`)

| File | What it checks |
|------|----------------|
| `agent-prompt.spec.ts` | An expanded prompt file stays open, and the page is not reloaded, when its module changes under it; "As sent" numbers the system files 1..N and their texts joined are the agent's `system.txt` |
| `cards.spec.ts` | A click on the body of a Moot, Crew or Agent card opens it; a crew link on a Moot card opens that crew |
| `filters.spec.ts` | Each page in `src/lib/page-definitions.ts` shows the filter of its scope; a new page is covered with no edit |
| `yaml.spec.ts` | Every detail page a list links to offers Description, YAML and JSON, and the YAML shows kind and name; a kind the fixtures hold no object of is marked "not covered" in the report |
| `copy-report.spec.ts` | The copied error report holds no token, kubeconfig context or server address |
| `conversations.spec.ts` | The new-conversation screen centres the ask box under "Ask the crew" and its button has its tooltip |
| `menu.spec.ts` | Moot archetypes before Crew archetypes; Moots before Crews before Agents |

## Kinds the YAML test skips

`yaml.spec.ts` opens a detail page of every kind the dashboard lists: the fixtures declare one object of each. A list with
no object fails the test. A kind that cannot exist on kind is named in `CANNOT_EXIST` with its reason, and the report shows
it as skipped:

| Kind | Why it is skipped |
|------|-------------------|
| Recruitment (`/recruitments`) | Only the operator creates one, on a crew's request over the bus (an admission policy refuses everyone else); the suite has no crew that asks. |
| MCPServerReport (`/mcpreports`) | The Reports list expands a row in place and links to no detail page (the page exists at `/mcpreports/<name>` but no list reaches it); the fixtures still declare one. |

## Adding a test

Every UI fix adds one browser test beside its unit test. Drive the page as a person does (roles and labels, not CSS,
where a role exists), assert the state after the action, and wait for state (`expect(...)` retries) and never for a
number of seconds. Take names and routes from the fixtures and the page definitions, not copies of them. A test
that changes an object puts it back in `finally`. If the test needs an object the fixtures lack, add it to
`fixtures/`.

A failed run keeps `dashboard/playwright-report` and `dashboard/test-results` (the Staging job uploads them);
`npx playwright show-trace <trace.zip>` replays a failure.

## Updating Playwright

`@playwright/test` is pinned to an exact version in `dashboard/package.json`, and Chromium follows it
(`npx playwright install chromium` fetches the build for that version). Change the version with `npm install
--save-exact` using the npm of `dashboard/.nvmrc`'s Node. The Node run image's digest is `NODE_IMAGE` in
`run.sh`; update it with the Node major in `.nvmrc`.
