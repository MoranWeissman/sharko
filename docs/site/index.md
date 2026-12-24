# Sharko

<p align="center">
  <img src="assets/sharko-mascot.png" alt="Sharko mascot" width="240">
</p>

<p align="center"><em>Addon management for Kubernetes clusters, built on Argo CD.</em></p>

!!! note "Sharko is open source and ready to try on your own clusters."
    Start with the
    [latest published v4 release](https://github.com/MoranWeissman/sharko/releases/latest).
    Before you run it, read [what we tested and the current limits](technical-preview.md).

![Adding kyverno from the Marketplace: search, select, preview file changes, and open a pull request.](assets/gifs/add-addon.gif){ loading=lazy }
<figcaption>Adding kyverno from the Marketplace: search, select, preview file changes, and open a pull request.</figcaption>

## What is Sharko?

Sharko helps you run the same addons on many Kubernetes clusters. Addons are things like
cert-manager, monitoring and logging. You pick which addons go on which cluster, from a web
page, a command line tool, or a REST API.

Sharko does not install the addons itself. It writes small files into your Git repo, and
[Argo CD](glossary.md#argo-cd) reads that repo and does the installing.

## Why use it

- **One place for all your clusters.** See every cluster and which addon version runs where.
- **Every change goes through Git.** Sharko opens a pull request for each change, so you can look
  at it first. You can see the exact file changes before the pull request is opened, with secret
  values hidden.
- **Your repo stays simple.** It holds a few small YAML files, not templates you have to keep up.
- **You can stop using Sharko.** If you remove it, every addon keeps running, because Argo CD was
  always the one installing them from Git. See [If You Remove Sharko](operator/removing-sharko.md).

## Quick start

You need a Kubernetes cluster with Argo CD on it, and Helm 3.

Install Sharko, read the first admin password, and open the web page:

```bash
helm install sharko oci://ghcr.io/moranweissman/sharko/sharko \
  --namespace sharko --create-namespace

kubectl get secret sharko-initial-admin-secret -n sharko \
  -o jsonpath='{.data.password}' | base64 -d

kubectl port-forward svc/sharko 8080:80 -n sharko
```

Then go to [http://localhost:8080](http://localhost:8080) and log in as `admin` with that
password. Sharko first asks you to pick a new password. A setup wizard walks you through connecting your Git repo and Argo CD.
The [Quick Start](getting-started/quickstart.md) page has every step.

## How it works

![Sharko and Argo CD run on the main cluster. Sharko opens pull requests on the GitOps repo, and Argo CD reads the repo and installs addons on each managed cluster.](assets/diagrams/01-hub-spoke.drawio.svg)

Sharko and Argo CD run on one main cluster (the "hub" in the picture). Sharko writes your
choices into Git, and Argo CD installs the addons on your managed clusters (the "spokes").

Your Git repo holds these files:

- `catalog.yaml`: the addons your team has approved.
- `managed-clusters.yaml`: the clusters Sharko looks after.
- `cluster-addons/<cluster-name>.yaml`: which addons are on for each cluster.
- `values/`: the Helm settings for each addon.
- `sharko-engine.yaml`: which version of Sharko's engine chart to use.

The engine chart, [`sharko-engine`](https://github.com/MoranWeissman/sharko/tree/main/charts/sharko-engine),
holds all the logic that turns these files into Argo CD Applications. It is signed and has a version
number. When a new engine comes out, you get a small pull request that changes that version
number.

Apart from its own settings, Sharko changes only two things directly, without Git: the Argo CD
connection for each managed cluster, and the secrets that some addons need. First-run setup
also adds your repo connection and the engine app to Argo CD once. Every change to your addons
goes to Git first.

You can make changes from the web UI, the command line tool, or the REST API. All three run the
same steps and open the same kind of pull request. [See the same change made three ways](getting-started/three-doors.md).

New to these words? See the [Glossary](glossary.md).

## Features

- A dashboard with the health of each cluster and the addon versions on it.
- A setup wizard that connects Git and Argo CD and sets up your repo.
- Take ownership of clusters that Argo CD already knows about, in one click.
- A preview of the exact file changes before any pull request is opened.
- One REST API behind the web page and the command line tool. Your own tools can call it too,
  with API keys.
- Addon secrets sent to your clusters from AWS Secrets Manager or Kubernetes Secrets.
- An optional AI helper for finding problems. It works with OpenAI, Claude, Gemini or Ollama.

![The Sharko dashboard, with cluster health, the addon version table, and recent pull requests.](assets/screenshots/dashboard.png){ loading=lazy }

## Project status

Sharko v4 is open source and ready to try on your own clusters. Tell us what you find.
Read [What we tested and current limits](technical-preview.md) to see what
works today and what does not. Changes in each version are in the
[Release Notes](release-notes.md).

<div class="grid cards" markdown>

-   :material-rocket-launch:{ .lg .middle } **Getting Started**

    ---

    Install Sharko and add your first cluster.

    [:octicons-arrow-right-24: Quick Start](getting-started/quickstart.md)

-   :material-book-open:{ .lg .middle } **User Guide**

    ---

    Everyday work: clusters, addons, values, upgrades.

    [:octicons-arrow-right-24: Read the guide](user-guide/clusters.md)

-   :material-tools:{ .lg .middle } **Operator Manual**

    ---

    Install, set up, secure and fix a Sharko server.

    [:octicons-arrow-right-24: Operator docs](operator/installation.md)

-   :material-console:{ .lg .middle } **API Reference**

    ---

    Every API endpoint, made from the code.

    [:octicons-arrow-right-24: API docs](api/overview.md)

</div>

## Try it without a cluster

If you want to look around first, run the demo. It uses fake Argo CD, Git and secrets, so nothing real is touched. The quickest way needs only Docker:

```bash
docker run --rm -p 127.0.0.1:8080:8080 ghcr.io/moranweissman/sharko:latest --demo
```

Open [http://localhost:8080](http://localhost:8080) and log in with `admin` / `admin`. Press Ctrl+C to stop it. Demo data only. No cluster, no Git repo, nothing to clean up.

The `127.0.0.1` in the command keeps the demo on your own computer. The password is known to everyone, so do not open it to your network. If port 8080 is taken, use another one, for example `-p 127.0.0.1:8081:8080`, then open [http://localhost:8081](http://localhost:8081).

If you would rather build it from source, the demo mode also runs on your own computer. It needs Go 1.26, Node.js 22 (20.19 or newer also works) and `make`. The first run installs the UI packages, so it takes a few minutes:

```bash
git clone https://github.com/MoranWeissman/sharko.git
cd sharko
make demo
```

If port 8080 is taken, pick another one: `make demo PORT=8081`.

Open [http://localhost:8080](http://localhost:8080) and log in with `admin` / `admin`.
