# End-to-End Testing

The Sharko end-to-end (e2e) suite is a Go-native test pack under `tests/e2e/`
that boots a real `sharko` HTTP server (in-process or via `helm install` into
a kind cluster), hits it with a typed API client, and asserts on the wire
responses. It supersedes the old `tests/e2e/setup.sh` + `kubectl port-forward`
shell flow and the legacy three-test stub from V1.x.

This guide is the developer reference: what's there, how to run it, how to
add to it, what knobs CI exposes. For the wider testing picture (unit /
component / API contract layers), see the [Testing Guide](testing-guide.md).

## Overview

The suite lives under `tests/e2e/` and is built around a re-usable harness:

```text
tests/e2e/
  harness/        — boot primitives (kind, sharko, GitFake, GitMock, API client)
  lifecycle/      — per-domain test files (cluster, catalog, auth, …)
```

Three-tier framing:

| Tier | What | Trigger | Cost |
|---|---|---|---|
| **Unit / component** | `internal/**/*_test.go`, `ui/src/**/__tests__/` | every PR (`ci.yml`) | seconds |
| **In-process e2e** | `tests/e2e/` with `make test-e2e-fast` | local + opt-in | ~30 s |
| **Helm-mode e2e** | Wave-D `cluster_test_*` files with `make test-e2e-helm` | every PR (`e2e.yml::helm-mode-e2e`) | ~5–8 min |
| **Full e2e (kind + argocd)** | `tests/e2e/` with `make test-e2e` | label `e2e`, nightly, manual | ~10–15 min |

Every file in `tests/e2e/` carries the `//go:build e2e` build tag, so the
default `go test ./...` excludes the suite. Opt in via `-tags=e2e`.

## Quick start

The fastest feedback loop, no docker / no kind required:

```bash
make test-e2e-fast
```

Runs the in-process tests only (~30 s on a laptop after first build). The
Sharko server is wired in-memory via `httptest`, the Git server is the
in-memory `harness.GitFake`, and the GitHub provider is the in-memory
`harness.MockGitProvider`. No external services are touched.

The full lane that exercises kind + argocd + the real Helm chart:

```bash
make test-e2e
```

Requires `docker`, `kind`, `kubectl`. Takes ~10–15 min on a laptop. Use the
opt-in PR label `e2e` to run this in CI without paying the cost on every PR.

To run a single domain:

```bash
make test-e2e-domain DOMAIN=Cluster
make test-e2e-domain DOMAIN=Auth
```

The `DOMAIN` value is plugged straight into `go test -run`, so any pattern
that matches the top-level test names in `tests/e2e/lifecycle/*_test.go`
or `tests/e2e/harness/*_test.go` works.

## Architecture

The harness exposes a small set of primitives. Tests compose them as needed:

| Primitive | Purpose |
|---|---|
| `harness.ProvisionTopology(t, req)` | Provision a kind topology (1 mgmt + N targets). Sentinel-labelled for safe destroy. |
| `harness.InstallArgoCD(t, c)` | Install ArgoCD's stable release into a kind cluster. |
| `harness.StartSharko(t, cfg)` | Boot Sharko in-process (default) via `httptest.NewServer`, or via `helm install` into a kind cluster (`SharkoModeHelm` / `E2E_SHARKO_MODE=helm`; see [Full-fidelity Helm mode](#full-fidelity-helm-mode)). |
| `harness.StartGitFake(t)` | In-memory `go-git` HTTP smart-protocol server hosting one repo. The URL fed into Sharko's Git config. |
| `harness.StartGitMock(t)` | In-memory `gitprovider.GitProvider` mock — overrides the real GitHub API for read/write paths. |
| `harness.NewClient(t, sharko, user, pass)` | Typed HTTP client that owns auth state (login + retry-on-401). |
| `harness.SeedUsers(t, sharko, users)` | Seed bootstrap users via the in-process `*api.Server`, bypassing the login rate limiter. |

Per-domain typed-client extensions live in `tests/e2e/harness/apiclient_<domain>.go`
(one file per slice — `apiclient_cluster.go`, `apiclient_catalog.go`, etc.).
They import `internal/models` and `internal/orchestrator` directly, so
schema drift breaks the harness at compile time — zero codegen, zero drift.

The full primitive surface is documented in `tests/e2e/harness/doc.go`.

## Writing a new e2e test

Create `tests/e2e/lifecycle/<domain>_test.go`. Minimum shape:

```go
//go:build e2e

package lifecycle

import (
    "testing"
    "time"

    "github.com/MoranWeissman/sharko/tests/e2e/harness"
)

func TestMyDomain(t *testing.T) {
    git := harness.StartGitFake(t)
    mock := harness.StartGitMock(t)
    sharko := harness.StartSharko(t, harness.SharkoConfig{
        Mode:        harness.SharkoModeInProcess,
        GitFake:     git,
        GitProvider: mock,
    })
    sharko.WaitHealthy(t, 10*time.Second)
    harness.SeedUsers(t, sharko, harness.DefaultTestUsers())
    admin := harness.NewClient(t, sharko, "admin", sharko.AdminPass)

    t.Run("HappyPath", func(t *testing.T) {
        got := admin.GetSomething(t, "param")
        if got.Field != "expected" {
            t.Fatalf("Field=%q want %q", got.Field, "expected")
        }
    })

    t.Run("InvalidInput_400", func(t *testing.T) {
        admin.PostSomethingExpect(t, badPayload{}, 400)
    })
}
```

Conventions:

- One top-level `TestXxx` per domain. Group endpoint-level scenarios as
  `t.Run("Subtest", ...)` so `make test-e2e-domain DOMAIN=Xxx` runs the
  whole slice as a unit.
- Add new endpoints to the typed client as a method on `*Client` in
  `tests/e2e/harness/apiclient_<domain>.go`, named after the handler
  (`GetClusters`, `PostAddonValues`, …).
- Don't fall back to raw `http.Client` — if the endpoint isn't in the
  typed client yet, add it. The test reads better and the next person
  writing a similar test gets the helper for free.

## Multi-cluster topology

Tests that need real Kubernetes use `harness.ProvisionTopology`:

```go
func TestSomethingNeedingClusters(t *testing.T) {
    // Skip when kind / docker / kubectl aren't on PATH. The harness
    // sets clear t.Skip messages, but explicit skips up-front make
    // CI logs faster to triage.
    if _, err := exec.LookPath("kind"); err != nil {
        t.Skip("kind not installed")
    }

    clusters := harness.ProvisionTopology(t, harness.ProvisionRequest{
        NumTargets: 2, // 1 mgmt + 2 targets
    })
    t.Cleanup(func() { harness.DestroyTopology(t, clusters) })
    mgmt, t1, t2 := clusters[0], clusters[1], clusters[2]
    _ = mgmt; _ = t1; _ = t2
}
```

Cluster names follow `sharko-e2e-{role}-{runID}` where `role` is `mgmt` or
`target-N` (1-indexed) and `runID` is a short timestamp+random tag.
Per-cluster kubeconfigs are written under `t.TempDir()` so they vanish on
test cleanup.

**Sentinel-label safety:** every node in every harness-provisioned cluster
carries `e2e.sharko.dev/test=true` plus run-id and role labels.
`harness.DestroyAllStaleE2EClusters` enumerates kind clusters and destroys
ONLY those carrying the sentinel — your dev cluster from
`scripts/sharko-dev.sh` is never touched. Don't broaden the destroy
criteria; the sentinel is the safety contract.

## Full-fidelity Helm mode

Helm mode boots a real Sharko Docker image into a kind cluster via
`helm install` and talks to it through a `kubectl port-forward`. It catches
integration bugs that in-process mode cannot — UI dropdown ↔ backend factory
drift, server-startup gating, ProviderConfig field reuse across ReinitializeFromConnection,
ArgoCD secret reconciliation timing — at the cost of ~3–5 min per test
(docker build dominates, ~1–3 min cold; ~20s warm via the
`SHARKO_E2E_IMAGE_TAG` cache).

Three primitives carry the mode end-to-end:

| Primitive | File | Role |
|---|---|---|
| `installSharkoHelm(t, kindCluster, cfg)` | `tests/e2e/harness/sharko_helm.go` | docker build → kind load → `helm upgrade --install` → `kubectl rollout status`. Returns `*HelmHandle`. |
| `bootstrapHelmSharkoAuth(t, helmHandle)` | `tests/e2e/harness/sharko_helm_auth.go` | Reads `sharko-initial-admin-secret` via client-go → spawns `kubectl port-forward svc/sharko -n <ns> :80` (random local port) → polls `/api/v1/health` → POSTs `/api/v1/auth/login` for a JWT. Returns `*AuthBundle`. |
| `StartSharko(t, cfg)` with `cfg.Mode = SharkoModeHelm` | `tests/e2e/harness/sharko.go` | Wires the two primitives above into the same `*Sharko` shape the in-process path returns, so the typed API client (`apiclient.go`) is mode-agnostic. |

### When to use Helm mode

- Testing the **auto-default provider path** — `rest.InClusterConfig()` only
  succeeds inside a real pod, so the ungate fix is invisible to in-process tests.
- Testing **UI ↔ backend contract end-to-end** — provider-type dropdown
  changes, registration wizard flows that hit the live router stack.
- Reproducing **operator-flow bugs** — port-forward, admin-secret bootstrap,
  ArgoCD reconciliation timing, RBAC against a real ServiceAccount.
- **Regression-pinning** a fix that came out of a live dev install — the
  three Wave-D tests (`TestClusterTest_*`) are exactly this: each pins a bug
  that the in-process suite missed.

### When NOT to use Helm mode

- Pure in-process logic tests — use the default `SharkoModeInProcess`.
- Anything that doesn't need the real K8s API surface.
- Any test where in-process can prove the same invariant in 30s vs Helm
  mode's 5 min — Helm mode is for things in-process *cannot* prove.

### Running locally

Prerequisites (all on `PATH`):

- `docker` — daemon must be reachable (the test skips with a clear message
  if `docker info` fails).
- `kind` — install via `brew install kind` or
  [kind.sigs.k8s.io](https://kind.sigs.k8s.io/).
- `helm` — install via `brew install helm`.
- `kubectl` — install via `brew install kubectl` or your distro's package.

Then:

```bash
make test-e2e-helm
```

This runs the three Wave-D Helm-mode tests
(`TestClusterTest_ArgoCDProvider`,
`TestClusterTest_ProviderAutoDefault_HappyPath`,
`TestClusterTest_ProviderCrossContamination_NamespaceSwitch`) with
`E2E_SHARKO_MODE=helm` and a `SHARKO_E2E_IMAGE_TAG` pinned to your current
short SHA, so back-to-back runs at the same commit reuse the previously-built
image (the harness probes containerd via `docker exec <kind>-control-plane
crictl images`).

To re-target a single Helm-mode test:

```bash
SHARKO_E2E_IMAGE_TAG=e2e-$(git rev-parse --short HEAD) \
  E2E_SHARKO_MODE=helm \
  GOTMPDIR=/tmp \
  go test -tags=e2e -timeout=20m -v \
  -run '^TestClusterTest_ProviderAutoDefault_HappyPath$' \
  ./tests/e2e/lifecycle/...
```

### Writing a Helm-mode test

The minimum shape (lifted from
`tests/e2e/lifecycle/cluster_test_provider_autodefault_test.go` — a regression
pin for the `serve.go` ungate fix):

```go
//go:build e2e

package lifecycle

import (
    "os/exec"
    "testing"
    "time"

    "github.com/MoranWeissman/sharko/tests/e2e/harness"
)

func TestMyHelmModeRegression(t *testing.T) {
    // ---- prereq guards: skip cleanly when host can't run kind+helm ----
    if _, err := exec.LookPath("kind"); err != nil {
        t.Skip("kind not installed; install via `brew install kind`")
    }
    if _, err := exec.LookPath("kubectl"); err != nil {
        t.Skip("kubectl not installed")
    }
    if _, err := exec.LookPath("docker"); err != nil {
        t.Skip("docker not installed (required by kind)")
    }
    if _, err := exec.LookPath("helm"); err != nil {
        t.Skip("helm not installed; install via `brew install helm`")
    }
    if out, err := exec.Command("docker", "info").CombinedOutput(); err != nil {
        t.Skipf("docker daemon not reachable: %v\noutput: %s", err, out)
    }

    // ---- safety: clean up stale e2e clusters from prior failed runs ----
    harness.DestroyAllStaleE2EClusters(t)

    // ---- provision topology + install ArgoCD ----
    clusters := harness.ProvisionTopology(t, harness.ProvisionRequest{NumTargets: 0})
    t.Cleanup(func() { harness.DestroyTopology(t, clusters) })
    mgmt := clusters[0]
    harness.WaitClusterReady(t, mgmt, 90*time.Second)
    harness.InstallArgoCD(t, mgmt)

    // ---- start Sharko via Helm — the load-bearing line is Mode + MgmtCluster ----
    gitfake := harness.StartGitFake(t)
    sharko := harness.StartSharko(t, harness.SharkoConfig{
        Mode:        harness.SharkoModeHelm,
        MgmtCluster: &mgmt,
        GitFake:     gitfake,
        // HelmOverrides: extra `--set key=value` pairs; nil keeps chart defaults.
    })
    sharko.WaitHealthy(t, 60*time.Second)
    admin := harness.NewClient(t, sharko)

    // ---- assert against the live HTTP surface ----
    var resp map[string]any
    admin.GetJSON(t, "/api/v1/providers", &resp)
    // ...
}
```

Conventions:

- Always include the **prereq + skip block** above. CI provisions all four
  binaries; local laptops may not. An explicit `t.Skip` is the contract.
- Always call **`harness.DestroyAllStaleE2EClusters(t)`** before
  `ProvisionTopology` — a panicked previous run can leave kind clusters
  behind that will starve docker of memory.
- Use **`harness.SharkoModeHelm` explicitly** rather than relying on
  `E2E_SHARKO_MODE=helm`. The env-var override is for `make test-e2e-helm`'s
  blanket re-routing; per-test code should be unambiguous.
- The typed API client (`apiclient.go`) is **mode-agnostic** — `admin.GetJSON`,
  `admin.PostJSON`, `admin.Do` all work identically against the
  port-forwarded URL.
- Document **why** the test needs Helm mode in a comment near the top — the
  in-process boot path is faster and reviewers will ask. The Wave-D files
  are the canonical examples ("Why SharkoModeHelm is required" subsections).

### Troubleshooting

**Test hangs on `helm upgrade --install` for 5 minutes then fails with
rollout timeout.** The Sharko pod failed to become Ready. The harness
auto-dumps `kubectl describe deployment/sharko` + `kubectl logs --tail=30`
on rollout-wait failure (see `dumpDeploymentState` in
`tests/e2e/harness/sharko_helm.go`); read those lines in the failed test
output. Most common cause: the Docker image build smuggled a config error
(env var or flag) that the binary rejects on boot.

**`docker build` runs every single test on a stable SHA.** The image cache
key is `SHARKO_E2E_IMAGE_TAG`. `make test-e2e-helm` defaults it to
`e2e-$(git rev-parse --short HEAD)`. If you're running `go test` directly
without setting it, the harness generates a fresh `e2e-<8-hex>` tag per
invocation — you pay the full build every time. Export
`SHARKO_E2E_IMAGE_TAG=e2e-$(git rev-parse --short HEAD)` once in your shell
and back-to-back runs hit the cache.

**`port-forward never printed Forwarding line within 30s`.** Either the
Sharko pod isn't actually Ready (rare — `helm --wait` + `kubectl rollout
status` gate this) or another `kubectl port-forward` is fighting for the
target svc. The harness uses the `:<svcPort>` random-local-port form
(`startSharkoPortForward` in `sharko_helm_auth.go`) so the host-side bind
should not collide; if it does, run `lsof -i -P | grep kubectl` to find
the offender.

**`secret <ns>/sharko-initial-admin-secret not found within 60s`.** The
auth-store writes that Secret during boot, but the write can race a few
hundred ms behind the readiness probe in practice. The harness already
polls for 60s; if you're hitting this, the auth-store is wedged — check
`kubectl logs -n sharko deployment/sharko` for an init failure (e.g.
panic in `cmd/sharko/serve.go` writeInitialAdminSecretCLI path).

**Test passes in `make test-e2e-helm` but the cluster `test` flow fails
with "git unreachable".** Host ↔ pod network gotcha. The in-cluster Sharko
pod cannot reach a `127.0.0.1:NNNN` URL on your laptop — that loopback
address means localhost *inside the pod*. Tests that drive a register or
sync flow through the real Git path either (a) skip the assertion (the
Wave-D `_HappyPath` test does this — it asserts on `/providers`
introspection instead of round-tripping through Git) or (b) front the
GitFake with a routable address via `harness.RewriteHostLoopbackForPod`,
which rewrites `127.0.0.1` / `localhost` / `[::1]` to
`host.docker.internal`.

**Platform notes for `host.docker.internal`:**

- **macOS / Windows (Docker Desktop):** works out-of-the-box — Docker
  Desktop pre-resolves `host.docker.internal` from inside kind pods to
  the host's gateway. No extra setup.
- **Linux:** kind clusters need
  `extraHosts: ["host.docker.internal:host-gateway"]` in the kind config
  (or an equivalent network setup). The harness assumes Docker Desktop
  semantics; Linux users running locally may need to extend
  `tests/e2e/harness/kind.go::WriteKindConfig` to inject the extraHost
  entry into the kind cluster definition.

**`make test-e2e-helm` fails clean on the first run, passes on the
second.** Stale image in containerd from a previous SHA. `make kind-down`
clears every `sharko-e2e-*` kind cluster (and with it the containerd
storage). The cleanup hook runs on `t.Cleanup` so a panicked test or
`^C` is the usual cause.

### CI wiring

`.github/workflows/e2e.yml` declares two jobs:

| Job | Trigger | Runtime | What it runs |
|---|---|---|---|
| `e2e` | label `e2e`, nightly, manual | ~10–15 min | `make test-e2e-report` — full suite. |
| `helm-mode-e2e` | **every** PR push | ~5–8 min | `make test-e2e-helm` — Wave-D subset. |
| `live-gitea` (task #65) | label `e2e`, nightly, manual | a few minutes | `TestGiteaLiveWriteLoop` against a `gitea/gitea` service container. See [Live-Gitea write loop](#live-gitea-write-loop-task-65) above. |

The split is deliberate. `helm-mode-e2e` is unlabelled and PR-blocking
because the maintainer chose runtime-honesty over speed: the real Helm
boot path is the path that ships, so a PR that breaks it should not be
mergeable. The `e2e` lane stays label-gated because its 15-min cost would
make every PR slower without a proportional bug-catch payoff over the
unit/UI matrix.

`helm-mode-e2e` installs `kind` + `kubectl` + `helm` (via
`azure/setup-helm@v4`) on top of the ubuntu-latest runner's pre-installed
`docker`, sets `SHARKO_E2E_IMAGE_TAG=e2e-${{ github.sha }}` so the
docker-build cache hits on workflow re-runs of the same commit, and uploads
deployment + ArgoCD diagnostics on failure (see the `Diagnostics on
failure` step in `e2e.yml`).

### Provider-types contract

A separate guard catches a class of UI ↔ backend drift that even Helm
mode would miss without explicit assertions: the Settings →
SecretsProviderSection dropdown is generated from the backend factory at
build time, not hardcoded.

| Concern | Location |
|---|---|
| Source of truth | `internal/providers/provider.go::New` switch |
| Generator | `cmd/gen-provider-types` (parses the AST, emits TS) |
| Generated artifact | `ui/src/generated/provider-types.ts` (gitignored? **No** — checked in) |
| CI guard | `Provider Types Up To Date` job in `.github/workflows/ci.yml` |
| Local regenerate | `make generate-provider-types` |

When you add a new provider arm to the `New()` switch, also run
`make generate-provider-types` and commit the regenerated TS file. CI's
`provider-types-up-to-date` job runs the generator and `git diff
--exit-code` — a stale TS file fails the PR with a one-line remediation
hint pointing at this same command.

The pattern mirrors the swagger-docs-up-to-date check
(`make` runs `swag init`, CI diffs the result). Both are zero-runtime
contracts — the generator is invoked at build/CI time, never at server
start.

### In-cluster gitfake

Helm-mode tests historically could not drive register / sync flows that
round-trip through Git: the in-pod Sharko couldn't reach a host-side
`harness.GitFake` listener (loopback semantics, see Known limitations),
and the production git-host whitelist in
`internal/service/connection.go::deriveProviderFromURL` accepts only
`github.com` and `dev.azure.com`. These gaps are closed by a Pod-deployed
gitfake + an opt-in env var.

**What it is.** A small Go HTTP server (built from
`tests/e2e/harness/gitfake/cmd/gitfake-server/`, image defined by
`tests/e2e/harness/gitfake/Dockerfile`) packaged as the
`sharko-gitfake:<tag>` image. The harness primitive
`installGitfakeIntoKind` in `tests/e2e/harness/gitfake_helm.go` builds
or reuses the image (same `SHARKO_E2E_IMAGE_TAG` cache pattern as
`installSharkoHelm`), `kind load`s it, and applies a Deployment + Service.
`installSharkoHelm` invokes it automatically, so every Helm-mode test
gets a reachable gitfake at `http://gitfake.default.svc.cluster.local`
for free — no per-test boilerplate.

**Why it exists.** Helm-mode tests need a Git URL that is (a) reachable
from inside a kind pod and (b) accepted by Sharko's connection validator.
Pinning the GitFake on the host is incompatible with (a); pointing at
the in-cluster gitfake URL is incompatible with (b) under production
defaults. The combination of an in-cluster Pod plus a test-only env var
solves both without weakening production semantics — the production
whitelist is unchanged and the env var is empty by default.

**The opt-in env var.** `SHARKO_E2E_GIT_HOSTS_ALLOWLIST` —
comma-separated additional hosts the connection validator accepts in
addition to the built-in `github.com` and `dev.azure.com`. Empty/unset
(the production default) = zero behavior change. `installSharkoHelm`
sets it via `--set e2e.gitHostsAllowlist=gitfake.default.svc.cluster.local`
on the Helm install. The chart guards the env entry behind a non-empty
check (see `charts/sharko/templates/deployment.yaml` around the
`SHARKO_E2E_GIT_HOSTS_ALLOWLIST` block), so production manifests rendered
from default values never surface the variable.

**Writing a Helm-mode test that uses gitfake.** The `*Sharko` returned
by `harness.StartSharko(t, cfg)` in Helm mode exposes
`sharko.GitfakeRepoURL` — the full Git remote URL on the in-cluster
service (e.g. `http://gitfake.default.svc.cluster.local/sharko-e2e.git`).
Point a Sharko connection at it; the URL passes the validator because
the host is on the allowlist.

```go
sharko := harness.StartSharko(t, harness.SharkoConfig{
    Mode:        harness.SharkoModeHelm,
    MgmtCluster: &mgmt,
    GitFake:     harness.StartGitFake(t),
})
sharko.WaitHealthy(t, 60*time.Second)
admin := harness.NewClient(t, sharko)

// sharko.GitfakeRepoURL is reachable from inside the Sharko pod.
admin.PostConnection(t, models.Connection{
    Name: "active", Provider: "github",
    Git: models.GitConfig{RepoURL: sharko.GitfakeRepoURL, ...},
})
```

**IMPORTANT — structural limitation.**
Sharko's `GitHubProvider` uses the go-github REST client hardwired to
`api.github.com`. Pointing a Sharko connection at the gitfake URL passes
URL validation, and gitfake speaks git-protocol (clone / push) faithfully,
but Sharko's GitHub-provider operations (`BatchCreateFiles`,
`CreatePullRequest`, …) still hit `api.github.com`. So gitfake is not
yet a complete drop-in for tests that exercise the full Sharko-driven
Git flow in Helm mode. Two workarounds today:

- **Test-cluster-style tests** (e.g. `TestClusterTest_ArgoCDProvider`):
  bypass Sharko's Git flow entirely by registering the target cluster
  directly via ArgoCD's REST API. The test exercises `ArgoCDProvider`
  against a real cluster Secret without depending on Sharko's Git side.
- **Tests that need full Git interception**: deferred to a future
  follow-up. Either a ghmock sidecar Pod that intercepts `api.github.com`
  traffic from inside the cluster, or making `GitHubProvider`'s base URL
  configurable.

**Troubleshooting.**

- **Pod not Ready.** Check `kubectl describe pod -n default -l app=gitfake`
  + `kubectl logs -n default -l app=gitfake`. The most common cause is
  the image not being loaded into kind — re-run `make build-gitfake-image`
  then re-trigger the test.
- **Allowlist env not set.** Confirm `helm get values sharko -n sharko`
  shows `e2e.gitHostsAllowlist` populated, and
  `kubectl exec -n sharko deploy/sharko -- env | grep SHARKO_E2E_GIT_HOSTS_ALLOWLIST`
  prints the expected value. If empty, the chart-side conditional in
  `charts/sharko/templates/deployment.yaml` suppressed the entry.
- **Connection-create still 400s.** Sharko's URL parser also rejects
  paths without `owner/repo` shape. Either use a 2-segment path in the
  gitfake repo name, or feed `owner` + `repo` fields directly on the
  connection payload instead of `RepoURL`.
- **Allowlist works but Git operations still hit github.com.** That's
  the `GitHubProvider` limitation above — gitfake is not yet a full Git
  mock from Sharko's REST perspective.

**CI integration.** Same `helm-mode-e2e` GH Actions job that already
runs the Wave-D Helm-mode tests; the gitfake Pod is installed
transparently as part of `installSharkoHelm`. No new label, no new job —
the env-gated allowlist is the only production-touching surface and it
stays off unless the chart values opt in.

## Live-Gitea write loop (task #65)

Every other GiteaProvider exercise in this repo talks to a fake: the
`internal/gitprovider` unit tests stub the Gitea REST API with `httptest`,
and the helm-mode gitfake primitive (above) speaks plain git-protocol, not
Gitea's API. `TestGiteaLiveWriteLoop`
(`tests/e2e/lifecycle/gitea_live_test.go`) is the one test in the suite
that drives `internal/gitprovider.GiteaProvider` against a **real** Gitea
server, so it catches drift between what the fakes assume and what Gitea
actually returns on the wire.

It walks the provider's full write surface in order: `TestConnection` →
`CreateBranch` → `CreateOrUpdateFile` (create, then update in place, with a
`GetFileContent` round-trip after each) → `BatchCreateFiles` (with
`ListDirectory` + `GetFileContent` reads) → `CreatePullRequest` →
`GetPullRequestStatus` ("open") → `MergePullRequest` →
`GetPullRequestStatus` ("merged") → `DeleteBranch`. Everything it creates
is removed afterwards on a best-effort basis (the branch, and the files
that land on the base branch once the PR merges), so repeat runs against
a long-lived Gitea instance don't pile up junk.

**It's fully opt-in.** With no env vars set, the test skips with one clear
line — `go test ./...` and `go test -tags e2e ./...` never touch the
network because of it.

### Env vars

| Variable | Required | Default | What it does |
|---|---|---|---|
| `SHARKO_E2E_GITEA_URL` | yes | — | Base URL of the Gitea instance, e.g. `http://localhost:3000`. Unset = the test skips. |
| `SHARKO_E2E_GITEA_TOKEN` | yes | — | API token with write access to the repo. Unset = the test skips. |
| `SHARKO_E2E_GITEA_OWNER` | no | `sharko-e2e` | Repo owner (usually the admin user CI creates). |
| `SHARKO_E2E_GITEA_REPO` | no | `sharko-e2e-live` | Repo name. Must already exist and be initialised (so a base branch is present) before the test runs. |
| `SHARKO_E2E_GITEA_BASE` | no | `main` | The base branch the test branches from and opens its pull request against. |

### Running in CI

`.github/workflows/e2e.yml`'s `live-gitea` job runs it on the same triggers
as the other two e2e jobs (label `e2e`, `workflow_dispatch`, nightly). The
job boots a `gitea/gitea` service container, waits for its API to answer,
creates an admin user + API token + an auto-initialised test repo via
Gitea's CLI and REST API, then runs
`go test -tags=e2e -run '^TestGiteaLiveWriteLoop$' ./tests/e2e/lifecycle/...`
with the env vars above pointed at the service container. No kind, no
Docker-in-Docker, no Sharko boot involved — just the test binary talking
straight to the service container over `localhost:3000`. The whole job
stays well under the workflow's shared time budget.

### Running locally

You need a Gitea instance of your own — for example:

```bash
docker run -d --name sharko-e2e-gitea -p 3000:3000 \
  -e GITEA__security__INSTALL_LOCK=true \
  -e GITEA__database__DB_TYPE=sqlite3 \
  gitea/gitea:1.23.5

docker exec sharko-e2e-gitea gitea admin user create \
  --admin --username sharko-e2e --password 'Sharko-E2E-Passw0rd!' \
  --email sharko-e2e@example.invalid --must-change-password=false
```

Then create an API token and an auto-initialised repo (via the Gitea web
UI at `http://localhost:3000`, or the same `curl` calls the CI job uses —
see the `live-gitea` job in `.github/workflows/e2e.yml` for the exact
commands), and run:

```bash
export SHARKO_E2E_GITEA_URL=http://localhost:3000
export SHARKO_E2E_GITEA_TOKEN=<your token>
export SHARKO_E2E_GITEA_OWNER=sharko-e2e
export SHARKO_E2E_GITEA_REPO=sharko-e2e-live
make test-e2e-gitea
```

Tear the container down with `docker rm -f sharko-e2e-gitea` when you're
done.

### Note on the git-host allowlist

This suite constructs `gitprovider.GiteaProvider` directly (the same way
`internal/demo` and the unit tests do) — it never goes through Sharko's
HTTP connection-creation path, so the git-host allowlist in
`internal/service/connection.go::deriveProviderFromURL` (see
[In-cluster gitfake](#in-cluster-gitfake) above) never comes
into play here. That allowlist's own gap — helm-mode tests needing an
env-gated escape hatch to point at a non-`github.com` host — was already
closed by the `SHARKO_E2E_GIT_HOSTS_ALLOWLIST` work described above; this
suite didn't need to touch it.

## Install and use suite

`tests/install` has three tests. Each does what a new user does, with nothing faked, on its own three
kind clusters (one for the hub, two for the spokes). A failure in one test never spoils another.

| Test | What it covers | Time in CI |
|------|----------------|------------|
| `TestInstallAndUse` | The core path. Installs ArgoCD with the Helm path from the docs, installs the Sharko chart with an image built from this commit, sets Sharko up with the CLI, registers two clusters, adds two add-ons (and the quickstart's first add-on, cert-manager, as a third), turns them on, checks they run on the spokes, then turns them off and checks that nothing is left. | about 25 minutes |
| `TestInstallChangeAddons` | Starts with the same ten steps (0 to 9), then turns kube-state-metrics on for both clusters. Changes its values by editing files in Git (a per-cluster override, a global change, a wrong shape caught by `sharko validate-config`, a values file that cannot be read). Then moves it up and down between three chart versions, for one cluster and for all clusters, as an operator with an API key. A Gitea webhook to ArgoCD keeps each edit fast. | about 30 minutes |
| `TestInstallClustersAndPeople` | Starts with the same ten steps, then turns kube-state-metrics on for both clusters. Makes users and API keys and checks what each role may do. Restarts the Sharko pod and checks that users, keys, the connection, the clusters, the add-on pods and Git are the same. Removes a cluster, gives it to ArgoCD by hand, and adopts it back. | about 32 minutes |

The three tests run side by side in CI, as the legs of one job. A leg costs a runner, not wall-clock time.
Locally they run one after the other, because only three kind clusters should be up at a time.

The commands in these stories are not copied into the tests. The suite reads them out of marked blocks in the
docs pages and runs those (see [Commands the install suite runs](#commands-the-install-suite-runs)).

```
make test-install                                      # TestInstallAndUse, about 25 minutes, needs docker, kind, kubectl, helm 3, go
make test-install INSTALL_TEST=TestInstallChangeAddons       # one of the other two, about 30 minutes
make test-install INSTALL_TEST=TestInstallClustersAndPeople
make test-install-all                                  # all three, one after the other, about 90 minutes
make test-install-clean                                # deletes only sharko-inst-* kind clusters that carry the install label
```

- It needs about 6 GB of free Docker memory (three kind nodes). Run it alone.
- The target points `KUBECONFIG` at a file that does not exist, so a call that forgets its own
  kubeconfig fails instead of reaching your default cluster. Helm and the CLI use temp folders.
- `INSTALL_KEEP=1` keeps the clusters after a failure. Delete them with `make test-install-clean`.
- `SHARKO_INSTALL_IMAGE=<ref>` uses an image that is already built (CI does this to use a build cache).
  `make test-install-all` builds the image, the CLI and the chart once and reuses them for the second and
  third test.
- On failure, diagnostics go to `$E2E_DIAG_DIR/<test name>/`. Tokens, API keys and passwords are replaced
  with `[hidden]` before anything is written. The diagnostics hold names, labels and annotations of the
  ArgoCD cluster Secrets, never their data.
- The engine chart that the commit pins (`internal/engineversion`) must already be published on ghcr.io.
  If you change `charts/sharko-engine/`, bump its version and publish it with the Engine Chart Publish
  workflow. Step 0 checks both.
- CI: job `install-e2e` in `e2e.yml` (the `e2e` label, dispatch, nightly) and `release-gate-install` in
  `release.yml` (part of the release evidence gate). Each runs the three tests as a matrix with
  `fail-fast: false`, and the gate waits for every leg.
- `tests/install/s3words_test.go` runs in a plain `go test ./...`. It fails when a sentence that the S3 tests
  check changes in the code, in the docs or in the suite without the others.

### Upgrade, rollback and the setup wizard

Two more tests in `tests/install` carry on from the same shared start, each with its own kind clusters.

| Test | What it covers | Time in CI |
|------|----------------|------------|
| `TestUpgradeAndRollback` | Installs the last published Sharko release the way its own docs said (image, chart and CLI are signature-checked with cosign first, with the signer taken from `operator/supply-chain.md`). Uses it: a cluster, two add-ons, one pull request left open, two users, an API key. Then `helm upgrade` to this commit, `helm rollback`, `helm upgrade` again, and a rollback between two revisions of this commit. After each move it checks what `operator/upgrading-and-rollback.md` promises: users, passwords, API keys, connections, the pull request Sharko is waiting on, clusters and add-ons are kept; sign-ins and Activity History are lost. | about 40 minutes |
| `TestSetupWizard` | Drives the real setup wizard in a real browser (Playwright, Chromium), from the login page to the Dashboard, against a Git repo with no commit at all. It checks what the screens say, closing the setup pull request in Gitea, the retry, the catalog step (one pull request for everything picked) and the Settings page. Then Go checks the files in Git and the apps in ArgoCD. | about 21 minutes |

```
make test-install-upgrade    # about 40 minutes, 2 kind clusters, needs cosign, git tags and the network
make test-install-wizard     # about 21 minutes, 1 kind cluster, needs Node 22
```

- **Which release is "the last one".** The highest plain `vX.Y.Z` Git tag that is not the tag being released.
  Fetch the tags first (`git fetch --tags`; CI uses `fetch-depth: 0`). `INSTALL_PREV_VERSION=4.1.0` picks
  another one. If the release cannot be pulled, the test fails in its first minute with: "The last release
  vX.Y.Z cannot be pulled. A user upgrading from it would fail here too."
- **Two kinds of previous release.** Below `UsersOwnedSince` (in `tests/install/prevrelease.go`) a release keeps
  users in the chart, so a rollback to it brings back the users it had. At or above it Sharko keeps the users
  itself. The test follows the page for each kind. A fast test checks that this version is the same one the
  page names in "From 4.1.1 Sharko keeps them", so the two cannot drift apart. If the launch tag is not
  4.1.1, change both together.
- **The one tolerance.** While a move runs, a small Pod asks the health address once a second. The page says
  the UI and API stay reachable, so more than two failed asks in a row fails the step. Two are allowed
  because Kubernetes switches the Service endpoint and kube-proxy needs a moment to follow.
- **The browser test never fakes anything.** `wizard/wizard.spec.ts` may not replace a request or call
  Sharko's API (`nofakes_test.go` fails if it does). It may call Gitea's API, because that is a person closing or
  merging a pull request in Gitea. Every sentence it expects has a `// from: <file> <name>` comment, and
  `wizard_sentences_test.go` (a plain `go test`, no browser) fails in seconds when the UI changes one. It also
  checks that every label, button and placeholder the spec looks for is still in `ui/src`.
- **Secrets in the browser files.** A Playwright trace keeps what was typed. Before anything is left on disk,
  every text file in it is cleaned of the passwords and tokens the suite knows. A trace that cannot be
  cleaned is deleted, and only the screenshots stay.
- **The nightly.** `e2e.yml` runs all the install tests at 03:00 UTC. The job `install-nightly-summary` writes one
  table (test, result, the first `STEP n` that failed) and fails when any test failed. `scripts/install-nightly-status.sh`
  prints the last three nights. A red night gets a fix, or a written reason in `next-version-list.md`, before
  the next release. No GitHub issue is opened for it.
- CI: jobs `upgrade-e2e` and `wizard-e2e` in `e2e.yml`, and `release-gate-upgrade` and `release-gate-wizard`
  in `release.yml` (both part of the release evidence gate).

### Variants

`TestInstallAndUse` also runs in three more shapes. One setting, `INSTALL_VARIANT`, picks the shape. The
default is `default`. A variant changes only what the table says. Nothing on the user's path is skipped.

| Variant | ArgoCD namespace | ArgoCD version | Git | What it adds |
|---------|------------------|----------------|-----|--------------|
| `default` | `argocd` | the docs' (v3.5.3) | Gitea | nothing. This is the run described above. |
| `gitops-ns` | `gitops` | the docs' | Gitea | Sharko is installed with the one setting the docs name, `argocdNamespace`. `connect` leaves `--argocd-namespace` out. After the first run it checks the saved connection, the engine pin file in Git, the AppProject and every ApplicationSet, the Role and RoleBinding of Sharko, and the cluster Secrets. At the very end it checks that the namespace `argocd` does not exist on the hub, and runs the [Check your install](../getting-started/check-your-install.md) steps against `spoke1`. |
| `argocd-oldest` | `argocd` | the newest ArgoCD that a Helm chart installs in the same minor line as the first version in `ui/src/generated/argocd-tested-range.json` | Gitea | The suite looks up the newest Helm chart whose ArgoCD is in the oldest tested minor line (for example v3.3), installs it, checks that `/api/version` says that chart's ArgoCD version, that this version is inside the tested range, and that the System page data shows the same version. |
| `github` | `argocd` | the docs' | a private GitHub scratch repo | Sharko is connected to GitHub. ArgoCD reads a private repo. At the end no pull request and no branch but `main` is left. Skipped without a token. |

The other tests (`TestInstallChangeAddons`, `TestInstallClustersAndPeople`, the upgrade test and the wizard
test) run in the default variant only. Their steps are not specific to a namespace or an ArgoCD version, and
the upgrade test starts from a release that may not support another ArgoCD namespace. Any other
`INSTALL_VARIANT` skips them with the reason.

Run one leg at a time on your own computer, because each leg has three kind clusters:

```
make test-install INSTALL_VARIANT=gitops-ns
make test-install INSTALL_VARIANT=argocd-oldest
make test-install INSTALL_VARIANT=github      # only from a network that can reach GitHub
```

- The cluster names say the leg: `sharko-inst-def-...`, `-ns-`, `-old-`, `-gh-`.
- The ArgoCD namespace is a per-run setting in the code. `nofakes_test.go` fails when the suite's source spells
  the default namespace out anywhere but `variants.go`, so a new hard-coded namespace cannot slip back in.
- The docs block commands are bound for the variant (`tests/install/docsteps/manifest.go`): the namespace of the
  ArgoCD commands and the ArgoCD chart version are the run's values. For the Sharko install, `gitops-ns` adds
  `--set argocdNamespace=gitops` and nothing else.
- `tests/install/docsteps/range_test.go` runs in a plain `go test ./...`. It fails when the sentence "Sharko is
  tested with ArgoCD vX.Y to vA.B" in `operator/install-argocd.md` does not match the tested range file, or the
  ArgoCD version the docs install is outside it. When the weekly ArgoCD matrix job moves the range, this fails
  until the docs move too.
- The first tested version is an exact patch version (for example v3.3.14), and the Helm repo may have no
  chart for it. So the `argocd-oldest` leg takes the newest chart whose ArgoCD is in the same minor line (v3.3).
  That changes what "the oldest" means: it is the oldest tested minor line, at the newest patch a chart
  installs, not the exact first tested patch. If no chart has an ArgoCD in that line, the leg fails with: "no
  argo-cd chart installs an ArgoCD in the v3.3 line; the tested range file and the Helm repo disagree". That is
  a finding, not a flake: change the range file or the docs, do not loosen the check.

**GitHub scratch repo, set up once by the owner** (about 10 minutes, with the private account only):

1. Make a **private** repo, for example `MoranWeissman/sharko-install-scratch`, with a file called
   `.sharko-install-scratch` on `main`. The suite refuses to touch a repo without that file: "this repo is not
   marked as a scratch repo; the suite would wipe it". On every run it closes the open pull requests, deletes
   every branch but `main`, and replaces `main` with one fresh commit (a README and the marker).
2. Make a fine-grained token for that repo only: Contents read and write, Pull requests read and write,
   Metadata read.
3. In the Sharko repo, add the secret `INSTALL_GITHUB_TOKEN` and the variable `INSTALL_GITHUB_REPO`
   (`owner/name`).

Without the token the `github` leg is skipped, and CI says so: "GitHub run skipped: INSTALL_GITHUB_TOKEN is not
set". A skip is never a pass. A wrong token fails at `connect`. To run it on your own computer, set both
settings in your shell, and do not do it from a network that blocks the private GitHub account.

ArgoCD reads Git every 3 minutes unless something tells it to refresh, so the `github` leg gets up to 3 minutes
more for each step that waits for ArgoCD (the table is in `tests/install/variants.go`). If Sharko does not ask
ArgoCD to refresh after a merge, users wait 3 minutes for every change. That would be a finding.

**In CI.** `install-e2e` in `e2e.yml` is a matrix. A pull request with the `e2e` label runs the default
variant only (the same three tests as before). A pull request with the `install-variants` label, a manual run
and the nightly run also run `gitops-ns`, `argocd-oldest` and `github`. The `github` leg has its own
concurrency group, so two runs never share the scratch repo. `release-gate-install` in `release.yml` runs the
default variant only (the three tests), and the release evidence gate fails when one of them fails. The three
variant legs are **report-only for now**: they run every night and show red or green there, and they are not
in the release gate. They become hard gates after three green nightly runs in a row. If someone makes one of
these jobs a required check, the matrix names ("Install and use (gitops-ns) / TestInstallAndUse") are the
strings to use, and renaming a leg later breaks that.

### Check your install

`make verify-install` runs the steps of the page [Check your install](../getting-started/check-your-install.md)
against a Sharko you name. The code is in `tests/verifyinstall`. It reads the commands out of the marked
blocks of that page, so the page and the check cannot drift apart. Its unit tests run in a plain
`go test ./...` with a pretend Sharko. `TestInstallAndUse` runs it for real as its last step (step 13) in the default run, which is in the release gate, and the `gitops-ns` leg runs it too, at the end of its own checks.

```
export SHARKO_URL=https://sharko.example.com
export VERIFY_CLUSTER=my-cluster
export SHARKO_VERIFY_USER=admin
export SHARKO_VERIFY_PASSWORD='...'   # export it, so it is not on a command line or in `ps`
make verify-install
```

The check has no go test time limit (`-timeout 0`). Every wait stops at its own deadline and the clean-up
runs after that, so a time limit from outside would only kill it before the clean-up. When your Sharko asks
for a review, the check prints the link of each pull request it opens (the `Review and merge:` line) and
waits for you to merge it. It waits for the merge that switches the add-on off before it removes the
add-on, because the server refuses to remove an add-on that is still on.

Never run it against anything but your own Sharko, or the suite's own kind install.

### Commands the install suite runs

Every `helm`, `kubectl` and `sharko` command that the install suite runs on the user's path comes from a
marked block in `docs/site`. If someone changes a marked command in the docs, the suite runs the changed
command, so a change that breaks the user's path fails the suite. If someone deletes a marked block, or
only its marker, a fast test fails on every pull request (it needs no kind and takes under a second).

**How to mark a block.** Put one HTML comment on its own line, right before the opening code fence, at the
same indent as the fence. Ids are lowercase letters, digits and dashes, and each id is used once in all of
`docs/site`. MkDocs drops the comment, so readers see nothing.

````markdown
<!-- verify: install-sharko -->
```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace
```
````

Then add the id to the list in `tests/install/docsteps/manifest.go`: the page, what the suite does with the
block (run it, read a value from it, or only parse it for now), and how its example values are bound. A
marker that is not in the list fails, and so does a list entry with no marker. That is on purpose: a marked
block that nothing runs would be false comfort.

**What the suite does with a block.**

- It reads the block without a shell. It follows `sh` for quotes, `\` and `#` comments, and it refuses
  everything else: pipes (the one exception is the `| base64 -d` tail, which Go decodes), `;`, `&&`, `>`,
  `$`, backticks, `( )` and shell functions. Only `helm`, `kubectl` and `sharko` may run.
- It puts the run's values in place of the example values (`prod-eu` becomes the spoke, `mypassword` the
  real password, and so on). Flag values are replaced by flag name, never by guessing. A value that is left
  over, or a `<placeholder>` that is left over, fails with the page, the line and the word.
- It never drops a flag that the docs show. It may only add the flags on the short allow-list in
  `docsteps/bind.go` (each has a written reason). The one difference to what a user types is the chart and
  image of the build under test.
- A block may not hold `--kubeconfig`, or a `--context` other than the placeholder `<argocd-context>`. The
  suite adds its own `--kubeconfig` to every command, so nothing can reach another cluster.
- Before every docs command, the transcript (`cli-transcript.txt`) and every failure message say
  `from docs/site/<page>:<line> (verify: <id>)`.

**What stays in the test, and why.** The kind clusters, Gitea, the build of the candidate and the engine
check are test setup, not user steps. The ArgoCD token is made with the same REST call the `argocd` tool
makes (the docs commands for it need a shell and the `argocd` tool); the suite only checks that those docs
commands name the `sharko` account. The API calls the docs show as UI steps stay API calls. The sentences the
CLI prints stay constants copied from `cmd/sharko`.

**Run the fast check.**

```bash
go test ./tests/install/docsteps/ -run TestDocsBlocksReady -count=1
```

It also runs in a plain `go test ./...`, so a docs-only pull request is covered. `nofakes_test.go` fails when
the suite's own source holds a value or command word that belongs to a block (the ArgoCD chart version, a
`sharko` subcommand, the Sharko chart address), so nobody can put a copy back.

## CI integration

`.github/workflows/e2e.yml` runs the full lane on three triggers:

- **`workflow_dispatch`** — manual ad-hoc runs from the Actions tab.
- **PR labelled `e2e`** — adding the `e2e` label to a pull request runs
  the suite against that PR. Cheap PRs stay on the unit/UI matrix in
  `ci.yml`; only label-tagged PRs pay the e2e tax.
- **Nightly schedule** — `0 3 * * *` (3am UTC) catches drift in the
  kind / argocd / helm chart triplet between PRs.

The job: checkout → set up Go (`go-version-file: go.mod`) → install kind +
kubectl → `make test-e2e` → cleanup stale `sharko-e2e-*` kind clusters.
Concurrency group `e2e-${ref}` cancels in-progress runs when a new commit
lands.

The fast in-process lane is **not** wired into `ci.yml` today — it runs
locally via `make test-e2e-fast`. Wiring it into the unit pipeline once
the suite stabilises is a follow-up.

## Reports

The e2e suite emits two machine-readable reports — coverage HTML and
JUnit XML — both written to `_dist/` (gitignored). Locally they're an
opt-in convenience target; in CI they're uploaded as artifacts and
surfaced inline as PR check-run summaries.

### First-time setup

```bash
make install-test-tools
```

Installs `gotest.tools/gotestsum` (Go's standard JUnit-emitting test
runner) via `go install`, which writes the binary to
`$(go env GOPATH)/bin/gotestsum` (typically `~/go/bin/gotestsum`). Only
needed once per machine.

You do **not** need to add `$(go env GOPATH)/bin` to your `$PATH` — the
report targets resolve `gotestsum` from that location automatically
(falling back to whatever `PATH` provides if you've already wired it up
yourself). So `make install-test-tools && make test-e2e-report` works
out of the box on a fresh checkout.

### Local report targets

| Target | Output | When to use |
|---|---|---|
| `make test-e2e-coverage` | `_dist/e2e-coverage.html` | Full suite + see which `internal/*` lines the e2e tests hit |
| `make test-e2e-fast-coverage` | `_dist/e2e-coverage.html` | Same, fast lane only (~30 s) |
| `make test-e2e-junit` | `_dist/e2e-junit.xml` | JUnit XML for CI tooling / IDE test panels |
| `make test-e2e-report` | both at once | One-shot for CI parity locally |

The key flag in every coverage target is `-coverpkg=./internal/...,./cmd/...`.
Without it, the profile only measures `tests/e2e/*` itself (useless —
the e2e tests are always 100% covered by definition). With it, the
report shows which lines of sharko's actual production code got
executed by the suite.

After running, the targets print absolute `file://` URLs that iTerm2,
Terminal.app, and the VSCode integrated terminal auto-linkify — Cmd+click
opens the report in your browser. Sample tail of `make test-e2e-report`:

```
==> JUnit XML:        file:///Users/you/code/sharko/_dist/e2e-junit.xml
==> Coverage HTML:    file:///Users/you/code/sharko/_dist/e2e-coverage.html
```

If your terminal doesn't linkify, fall back to `open` / `xdg-open`:

```bash
open _dist/e2e-coverage.html      # macOS
xdg-open _dist/e2e-coverage.html  # Linux
```

The bottom of the test output also prints a one-line summary like
`total: (statements) 42.7%` from `go tool cover -func | tail -1`.

### CI integration

`.github/workflows/e2e.yml` runs `make test-e2e-report` instead of
`make test-e2e`, so every triggered run produces both reports. Two
artifacts and one check-run drop out of each run:

- **`e2e-coverage-<run>`** — `e2e-coverage.html`, downloadable from
  the run's Summary page (Artifacts section). 30-day retention.
- **`e2e-junit-<run>`** — `e2e-junit.xml`, ditto. 30-day retention.
- **`E2E Test Results`** check-run — published by
  [`dorny/test-reporter`](https://github.com/dorny/test-reporter)
  using the `java-junit` reporter (Go's gotestsum-emitted JUnit shape
  is compatible). Renders inline on the PR's Checks tab with
  per-test pass/fail and stack traces. `fail-on-error: false` so a
  reporting hiccup never masks the underlying suite result.

The `dorny` step needs `checks: write` and `pull-requests: write` on
the job; both are declared at the top of `e2e.yml`.

## Env-var matrix

| Variable | Default | What it does |
|---|---|---|
| `E2E_KIND_IMAGE` | `kindest/node:v1.31.0` | kindest/node image used by `ProvisionTopology`. Override to test against a different K8s minor. |
| `E2E_KIND_BIN` | `kind` | Path to the `kind` binary. |
| `E2E_KUBECTL_BIN` | `kubectl` | Path to the `kubectl` binary. |
| `E2E_SHARKO_MODE` | `in-process` | `helm` switches `StartSharko` to the real `helm install` path. See [Full-fidelity Helm mode](#full-fidelity-helm-mode). |
| `SHARKO_E2E_IMAGE_TAG` | unset (fresh `e2e-<8-hex>` per call) | When set AND the tagged image is already in the kind node's containerd, skip the docker build + kind load roundtrip. `make test-e2e-helm` defaults this to `e2e-<short-sha>`. |
| `E2E_HELM_BIN` | `helm` | Path to the `helm` binary. |
| `E2E_DOCKER_BIN` | `docker` | Path to the `docker` binary. |
| `E2E_OFFLINE` | `0` | When `1`, tests skip live network catalog reads (ArtifactHub, GitHub raw fetches). Useful in air-gapped CI runners. |
| `E2E_SKIP_KIND` | unset | When set, kind-required tests skip themselves regardless of binary availability. Use on saturated dev hosts where Docker Desktop is at capacity. |
| `E2E_AI_API_KEY` | unset | When set, `TestAIInvocation` actually invokes the AI provider; otherwise it skips. |
| `E2E_GIT_BACKEND` | `mock` | `github` switches the Git provider to live GitHub (foundation hook present, full wiring deferred — see Known limitations). |
| `GOTMPDIR` | `/tmp` (set by Make) | Forces go-test temp dirs out of `/var/folders` on macOS to avoid disk-pressure flakes. |
| `E2E_DIAG_DIR` | unset (CI sets `$GITHUB_WORKSPACE/_dist/kind-diagnostics`) | When set, a failed kind-backed test saves its own clusters (nodes, pods, events, ArgoCD logs, kind node logs, host load) under `<dir>/<TestName>/<cluster>/` before they are deleted. Use an absolute path. |

## Troubleshooting

**`make test-e2e-fast` hangs on a kind-using test.** The fast lane regex
explicitly excludes the five kind-required top-level tests
(`TestHarnessKindMultiCluster`, `TestPerClusterAddonLifecycle`,
`TestClusterLifecycle`, `TestConnectionsDiscoverAndTest`,
`TestFleetStatusWithArgocd`). If you've added a new kind-using test,
extend the exclusion in the `test-e2e-fast` target's `-run` regex.

**`kind create cluster` fails with `kubeadm init: killed`.** OOM. Docker
Desktop's allocated memory isn't enough. Bump it (Settings → Resources →
Memory) to at least 8 GB, or run `make kind-down` to clean stale clusters
that may be holding RAM.

**Four-or-more-cluster tests time out on macOS.** Docker Desktop on
Apple Silicon saturates around 4 simultaneous kind clusters. Run kind-using
tests serially (`go test -p 1 ...`) or split the topology into two
sequential `ProvisionTopology` calls.

**A kind test failed in CI: "node not Ready" or "argocd-server not
Available".** Download the `*-kind-diagnostics-*` artifact of the failed
run. Each failed test has its own folder there, with the node status,
pod events and ArgoCD logs of its clusters, saved just before they were
deleted. The `make` targets that run both kind-backed packages pass
`-p 1` on purpose: run together, their clusters came up at the same time
on one CI runner and the nodes were too slow to become Ready.

**`make test-e2e-fast` is slow (~60 s).** First run pays the `go build`
cost for the e2e build tag. Subsequent runs (no code changes) hit the
test cache and finish in ~10 s. Use `-count=1` if you genuinely want a
fresh run.

**`Resource temporarily unavailable` from kind.** Docker socket
contention. `kind get clusters` and `kind delete cluster` from another
shell can collide with the harness's parallel provisioning. Run
`make kind-down` to fully reset, then re-run.

**Stale clusters from a previous run.** The harness destroys what it
created via `t.Cleanup`, but a panicked test or `^C` can leave clusters
behind. `make kind-down` enumerates `sharko-e2e-*` and destroys them all.

## Known limitations

- **No demo argocd in the harness yet.** Tests that need argocd call
  `harness.InstallArgoCD(t, c)` against a real kind cluster. A faster
  in-process argocd shim is on the V2.x backlog.
- **Helm-mode tests cannot reach the host's GitFake from inside the pod.**
  The `harness.GitFake` listens on `127.0.0.1:NNNN` on the host machine;
  inside the in-cluster Sharko pod that loopback address points at the
  pod itself, not the host. Wave-D Helm-mode tests sidestep this by
  asserting on read-only introspection endpoints
  (`GET /api/v1/providers`) rather than driving register/sync flows that
  would round-trip through Git. A routable host-network mode (or moving
  GitFake into the cluster as a Service) is a follow-up.
- **Helm `Fetcher` has no test seam.** Preview-merge and annotate paths
  reach the network for chart pulls. Tests that hit those paths skip
  when the network is unavailable; a `Fetcher` interface + mock is the
  next refactor.
- **`/connections/test-credentials` builds a fresh GH provider per call.**
  The harness's `MockGitProvider` injection is bypassed for that one
  endpoint. Tests assert on the request-shape error (4xx) rather than
  on a mocked success path.
- **`E2E_GIT_BACKEND=github` is a placeholder.** The flag is parsed and
  threaded through but the live-GitHub backing isn't fully wired. Do
  not rely on it in V124.

## Coverage

Per-domain test-file map (top-level test → file → endpoint count):

| Top-level test | File | Endpoints exercised |
|---|---|---|
| `TestHealthEndpoint`, `TestFoundationStack`, `TestHarness*` | `harness/*_test.go` | harness self-tests |
| `TestClusterLifecycle` | `lifecycle/cluster_test.go` | 21 subtests, 15 cluster endpoints |
| `TestPerClusterAddonLifecycle` | `lifecycle/addon_cluster_test.go` | per-cluster addon CRUD + sync |
| `TestAddonAdmin`, `TestAddonSecretsLifecycle` | `lifecycle/addon_admin_test.go` | catalog + custom addon admin |
| `TestCatalogReads`, `TestMarketplaceAddFlow` | `lifecycle/catalog_test.go` | catalog reads + marketplace add |
| `TestAuthFlow`, `TestAuthUpdatePassword`, `TestTokensCRUD`, `TestRBACEnforcement` | `lifecycle/auth_test.go` | login + token CRUD + role enforcement |
| `TestConnectionsCRUDAndInit`, `TestConnectionsDiscoverAndTest` | `lifecycle/init_test.go` | connections + initial setup |
| `TestAIConfig`, `TestAIInvocation` | `lifecycle/ai_test.go` | AI provider config + invocation |
| `TestGlobalValuesEditor`, `TestPerClusterValuesOverride` | `lifecycle/values_test.go` | global + per-cluster values + AI opt-out |
| `TestPRTracking`, `TestNotificationsLifecycle` | `lifecycle/pr_test.go` | PR tracker + notifications |
| `TestDashboardAndReadsInProcess`, `TestFleetStatusWithArgocd` | `lifecycle/dashboard_test.go` | dashboard + observability + reads |
| `TestGiteaLiveWriteLoop` (task #65) | `lifecycle/gitea_live_test.go` | live-Gitea GiteaProvider write loop (env-gated, skips without `SHARKO_E2E_GITEA_URL`) |

For the broader strategy and gap analysis, see the design doc
`docs/design/2026-05-13-test-coverage-strategy.md` in the repo (not
published to the docs site).
