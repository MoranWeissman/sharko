# What we tested and current limits

**Sharko is open source and ready to try on your own clusters.** Start with the
[latest published v4 release](https://github.com/MoranWeissman/sharko/releases/latest).
This page says what we tested and where the current limits are, so you know
what to expect before you run it.

The supported setup today is one Sharko instance, one team, one ArgoCD
installation and one addons repository. The activity history is held in memory
only, and high availability is not supported yet.

This page sets out where the limits are today, and a safe way to
try Sharko. No independent external security assessment of this
repository has been completed. The review work the project has done on itself,
what it found, and what it did not cover, is written up in
[Security review history](developer-guide/security-review-history.md).

---

## Suitable today

- **Reading the code and the repository to decide whether Sharko fits.**
- **A test or staging environment** is the easiest place to start, with
  clusters that are not serving production traffic, and with credentials that
  only reach those clusters.
- **Trying the GitOps workflow** — validate, preview, open a pull request — to
  see whether the shape of it suits you.
- **A small fleet run by one team**, in an environment where an unplanned
  sign-out is an annoyance rather than an incident. Sharko is built for one
  team with one ArgoCD and one addons repository, and that is the case it
  handles properly.
- **Reading a fleet you already run.** Sharko can be pointed at an existing
  ArgoCD and used to look, and it joins an existing setup as a guest without
  taking ownership. **This is the lowest-risk way to evaluate Sharko against
  something real.**

## Not yet supported

- **Anything where the activity history is a compliance requirement.** The
  history is held in memory, it does not survive a restart, and no setting
  changes that. See section 4.
- **More than one team who must not see each other's clusters.** Sharko's
  three roles apply to the whole installation. There is no way to give an
  operator access to some clusters and not others. Everyone who can sign in
  can see the whole fleet.
- **High availability.** Sharko runs as a single pod and cannot be given a
  second one. See section 5.
- **Real production credentials, before your own security review.** Section 2
  sets out what somebody who took over the Sharko pod would have: the
  credentials to every cluster ArgoCD knows about, and write access to your
  addons repository. No reviewer outside this project has checked that work.
- **Chart repositories that need a sign-in.** Catalog repository addresses
  must be credential-free — see section 1. Naming a Kubernetes Secret or an
  AWS Secrets Manager entry instead is work for a later version.
- **GitHub Enterprise Server.** GitHub Enterprise Server is not supported yet. Sharko's GitHub support talks to github.com only. If you choose GitHub with an address that is not on github.com, Sharko refuses it and sends your token nowhere. Use github.com, Azure DevOps, or Gitea.
- **Anything hosted where you do not control how many copies run.**
- **Installing it and then leaving it alone.** Expect bugs, expect things to
  change between releases, and expect to read the release notes.

## What we tested, and how

Not every choice Sharko offers has been run against the real thing. This is the honest list, so you know which parts have been proven and which have not.

| How far it was tested | What | How |
|---|---|---|
| **Tested end to end in CI** | Kubernetes 1.31 on kind clusters. Gitea as the Git host. Kubernetes Secrets as the secrets store. ArgoCD v3.3 to v3.5. | A release is not published unless the install-and-use suite passes on it. It installs Sharko from the chart, runs first-run setup, registers clusters, adds, turns on, upgrades, downgrades and removes add-ons, makes users and API keys, restarts the pod, and does a `helm upgrade` from the previous release and a rollback. Two more runs check ArgoCD in another namespace and the oldest ArgoCD we promise. They run every night, and they do not stop a release yet. A weekly job tries the newest ArgoCD versions and opens a pull request with the result. Those pull requests were not merged, so the range Sharko shows (v3.3 to v3.5) is the one these tests run. ArgoCD v3.6 passed the weekly check on 7 December, but this release does not claim it yet. |
| **Walked by hand on real services** | GitHub.com, last walked by hand on 4.1.0. It has not been walked on any 4.2 release yet. AWS Secrets Manager with EKS and Pod Identity (no access keys), tested live on 4.2.1 on two real EKS clusters. | A person ran GitHub.com by hand. The EKS run used Sharko's REST API with Gitea as the Git host, not the web page, and no automatic test repeats it for AWS. |
| **Built and unit-tested only** | Azure DevOps as the Git host. The AI assistant's answers from real providers (OpenAI, Claude, Gemini, Ollama). | The code is tested with fakes. It has never been run against the real Azure DevOps or the real AI providers. Expect rough edges and tell us. |
| **Refused** | GitHub Enterprise Server. | Sharko's GitHub support talks to github.com only. See "Not yet supported" above. |

If a part you need is in the last two rows, try it on a test repository first.

### What was tested on 4.2.1

- Tested live on 4.2.1: AWS Secrets Manager on two real EKS clusters, through the API only.
- GitHub.com was tested by hand on 4.1, not yet on 4.2.1.
- Azure DevOps is tested only against a fake service.

---

## 1. How Sharko keeps credentials out of what it says

Sharko classifies values by their type, not by reading what they say. Error messages from credential stores are replaced with safe fixed sentences. Repository addresses lose their entire sign-in section (both username and password). The logger blanks anything that looks like a credential.

For the technical details of how this works in the code, see the [Developer Guide](developer-guide/security-review-history.md).

### Private catalog repositories are not available yet

A Helm chart repository that needs a sign-in is a normal thing to have, and
the normal way people write one down is to put the token inside the address:

```
https://a-token@charts.example/org/charts
```

Sharko will not save that, and this is deliberate. A catalog entry is written
into a YAML file and committed to your Git repository. Git keeps everything:
once a token is in a commit it is also in every clone, every fork, every build
cache and every backup you have. Editing the file afterwards does not take it
back. So Sharko refuses the address at the point you type it, rather than
saving it and warning you about it later.

Two things follow from that.

**Catalog repository addresses must be credential-free.** The rule Sharko
applies is:

> Catalog repository URLs must be ones Sharko can
> read in full: a host, an optional port, and an optional path. User
> information in the address, a query string, and a fragment are all refused,
> and so is an address Sharko cannot read. Use a credential-free base URL.

That is the whole rule, and it is a bit wider than "no tokens" on purpose.
Sharko checks the *shape* of the address — is there anywhere in it a secret
could be sitting — and never tries to judge whether the text there looks
secret. A checker that judges the text stops working the first time somebody
writes a token in a shape nobody predicted. The price is that an ordinary
address like `https://charts.example/org/charts?ref=main` is refused too, even
though there is nothing secret in it. Take the `?ref=main` off and it is
accepted.

An address Sharko cannot read at all is refused for the same reason — a port
that is not a number, say. If Sharko cannot read the address, it cannot tell
whether anything is hiding in it, and "I could not tell" is not a yes.

A scheme is optional, and an `@` in the path is not user information, so
`charts.example/org/charts` and `https://charts.example/org/charts@v1` are
both accepted.

**Sharko never quietly cleans the address up for you.** It refuses and says
which field to fix. Saving a stripped-down version would mean the entry in
your repository is not what you typed, and the first you would hear of it is a
catalog that cannot reach its charts.

**If you have already committed a token, rotate or revoke it.** This matters
more than anything else on this page. If a catalog file in your repository
already carries an address with a token in it, editing the file is not enough
— the token is still sitting in your Git history, and anyone who can read the
repository, or any old clone of it, can still read the token. Revoke or
rotate that credential at the place that issued it, then remove it from the
history with a tool such as `git filter-repo`, then put a credential-free
address in the file.

While such an entry is still in your file, Sharko keeps running and every
other addon keeps working. That one addon comes back marked unusable, with
the file and field named — never the address itself. Sharko will not deploy
it, will not reach out using it, and will not show it. Any change to the
catalog file is refused until you fix that entry, because writing the file
again would put the token in a fresh commit.

**Pointing at a private repository by reference is work for a later
version.** Naming a Kubernetes Secret or an AWS Secrets Manager entry instead
of writing the token into the address is the shape this should take, and it is
not built yet.

### Who can do what

Sharko has three roles: **viewer**, **operator** and **admin**. Destructive
and configuration-changing actions — deleting a connection, removing a
cluster, creating or deleting users, changing someone's role, turning on
automatic merging of pull requests, changing AI settings — require admin.

Signing in gives you a session token that lasts **24 hours**. There is no
refresh and no "remember me": when the day is up, you sign in again.

Long-lived API tokens for pipelines are stored only as a bcrypt hash, never
in plain text, and they survive a restart. The plain value is shown to you
once when you create it and never again. Tokens expire after 90 days by
default. An expired token gets a message naming it; an unknown or revoked
token gets a flat "unauthorized" — deliberately, so nobody can use the error
message to find out which token names exist.

Sharko creates an admin account with a random password the first time it
starts with no users configured. It does not run without authentication.

---

## 2. What Sharko can do to your clusters and your repository — the worst case

If someone took over the Sharko pod, here is what they would have. This is
read from the chart in `charts/sharko/`, not from memory.

### Inside ArgoCD, which is a separate question

Everything below is Kubernetes permissions. ArgoCD keeps its own, separate
set, and **installing Sharko does not change them.** The chart contains no
job, no install hook and no template that edits ArgoCD's permission settings.
What Sharko may do inside ArgoCD is exactly what the ArgoCD account you gave
it a token for is allowed to do, and that is yours to decide.

An earlier version of the chart did edit those settings during install. It
was removed rather than written up: one product's installer quietly narrowing
another product's shared policy is the wrong shape however carefully it is
written.

Sharko needs to read Applications, AppProjects and clusters from ArgoCD, or
it has nothing to show you. It does **not** need permission to make ArgoCD
sync an application in order for addons to be deployed. Sharko changes files
in your repository and opens a pull request; when that merges, ArgoCD picks
the change up and applies it by itself. Git says what should be running and
ArgoCD makes it so — Sharko is not standing in that path.

One thing does ask ArgoCD to sync directly: the **Restart sync** action on an
addon, and the same recovery running by itself after one of Sharko's pull
requests merges. That is a shortcut for one stuck situation, not how addons
reach your clusters. Without the permission it is unavailable and says so in
plain words — nothing is left half-done and nothing reports success it did
not have. Granting it is optional and is described in
[Letting Sharko restart a sync](operator/security.md#letting-sharko-restart-a-sync).

### Across the whole cluster Sharko runs on

Read-only, and only two things:

- **Get, list and watch ArgoCD Applications, AppProjects and
  ApplicationSets.** Nothing may be changed cluster-wide.
- **Get and list Nodes.** This is only for the node count on the dashboard.
  Turn it off with `config.nodeAccess=false` if you do not want it.

Sharko has **no cluster-wide read of Secrets**. It used to, and that was
removed — a cluster-wide `list` on Secrets hands over their contents.

### In the ArgoCD namespace (`argocd` by default)

This is where the real power is:

- **Full read and write on every Secret in that namespace** — get, list,
  watch, create, update, patch, delete. It is not restricted to the Secrets
  Sharko made. The ones Sharko is there for are the cluster connection
  Secrets, which hold the credentials ArgoCD uses to reach every cluster in
  your fleet. Anything else anyone keeps in that namespace is readable and
  writable too.
- **Patch and delete ApplicationSets, and patch Applications.** This exists
  only for taking over a fleet that an older Sharko set up, and it is
  needed because the old setup would otherwise delete running workloads when
  its inputs changed.

### In Sharko's own namespace

- **Read every Secret in the namespace** — get and list, with no list of
  names and no exception. This is the same grant described in the next
  section, and Sharko's own namespace is always on that list: the chart adds
  it whether or not you asked for it, and you cannot switch it off from
  values. `list` on Secrets hands over their contents, not only their names.
  So if you install Sharko into a namespace that already holds other
  people's Secrets, Sharko can read all of them, and so can anyone who takes
  over the Sharko pod.
- Write on a short list of Sharko's own named Secrets, and nothing else: its
  own configuration, its saved connections, its AI settings, its API tokens,
  its first-run admin password, and its migration state.
- Permission to **create** Secrets generally. Kubernetes cannot restrict
  `create` to specific names, so this cannot be narrowed further.
- Read, list, create, update and delete ConfigMaps — all of them in that
  namespace, not a named list.
- Create Kubernetes Events, and patch them (a repeat of an Event is a patch,
  not a new Event).

**What you can do about this.** Give Sharko a namespace of its own and put
nothing else in it. That is the whole fix, it costs nothing, and it turns
"reads every Secret in the namespace" into "reads its own Secrets". If you
install Sharko beside other things, assume Sharko can read their Secrets.

### In whichever namespaces you configure for the Kubernetes-Secrets backend

Get and list on Secrets — read-only, but **every** Secret in each of those
namespaces, not only the ones Sharko put there or was told to fetch. The
namespaces are the ones you named in `rbac.k8sSecretsProviderNamespaces`,
plus Sharko's own namespace, which is always added on top of your list.

So keep unrelated Secrets out of any namespace you name there. A namespace
on that list is a namespace Sharko can read end to end.

### Outside Kubernetes

- **Sharko holds a Git token** that can write to your addons repository, and
  it opens pull requests with it. If you turn on automatic merging, it
  merges them too. The setup guides ask for a token with `repo` scope on
  GitHub or read/write on Azure DevOps, so that token can do anything in
  that repository.
- **Sharko reaches your fleet's clusters directly** to create, update and
  delete addon Secrets there. It only deletes Secrets that carry its own
  ownership label.
- **Sharko can read your secrets backend** — AWS Secrets Manager or
  Kubernetes Secrets — for whatever it has been given access to.

### So the worst case is

Someone who takes over the Sharko pod can read the credentials for every
cluster ArgoCD knows about, and can write to your addons repository. That is
the whole fleet. They can also read every Secret in the ArgoCD namespace,
every Secret in the namespace Sharko was installed into, and every Secret in
any namespace named in `rbac.k8sSecretsProviderNamespaces` — whether or not
those Secrets have anything to do with Sharko.

Treat the namespace Sharko runs in as being as sensitive as the ArgoCD
namespace itself, and give Sharko a namespace with nothing else in it.

The pod itself is locked down as far as it goes: it runs as a non-root user
(1001), with a read-only root filesystem, no privilege escalation, and every
Linux capability dropped.

---

## 3. Connection kinds Sharko can only partly check, and the legacy one

Sharko can look at a cluster's ArgoCD connection and tell you whether it
matches what your repository says it should be. **How much of that it can
honestly check depends on where the cluster's credentials live.**

The rule underneath is worth stating on its own, because everything else
follows from it: **Sharko never builds the "expected" side of the comparison
out of the live connection it is checking.** Doing that would compare the
connection with itself, match every time, and report a badly broken
connection as fine. Where Sharko has no independent copy of the credentials,
the honest answer is a narrower check — not a guess.

**A cluster whose credentials Sharko cannot read independently can never be
reported as fully in sync.** Saying "in sync" would be a claim about
something Sharko did not look at.

There are seven kinds.

### Fully checkable — one kind only

**Credentials stored in your secrets backend.** Sharko can go and fetch the
stored sign-in file itself, rebuild the whole expected connection from it
plus your repository, and compare everything, credentials included. This is
the only kind that can be reported as fully in sync.

### Partly checkable

**EKS token.** Your secrets backend holds the details needed to *create* a
short-lived sign-in token, not a token. So there is no credential on the
expected side to compare against — nothing to compare, rather than two
things that never match. Labels and the plain connection facts are checked;
the credential blob is not. Checking creates no token. Sharko will still
offer to rewrite the connection from your backend, because "I cannot prove
this is right, but I can make it right" is a useful thing to be able to
offer.

**Pasted kubeconfig — this is the legacy one.** The cluster was registered
by pasting a kubeconfig in. Those credentials went into the ArgoCD Secret
and were kept nowhere else, so there is no second copy for Sharko to check
against. Only the labels, which come from your repository, can be checked.
Worse, if that Secret is ever deleted, Sharko cannot rebuild it — the only
copy is gone.

Pasting credentials is **turned off by default** and an admin has to switch
it on. If you have clusters registered this way, there is a guide for moving
them off it: [Migrating off pasted
credentials](operator/migrate-inline-credentials.md).

**No recorded credentials source.** Sharko does not know where this
cluster's credentials are kept, so it checks only labels and the plain
facts. **This is the one most people will actually hit.** Sharko records the
credentials source on each cluster entry, and that field did not always
exist — so *every install upgraded from an older Sharko* has records without
it, and every one of those lands here. Sharko never guesses and never fills
the field in behind your back.

**A source Sharko does not recognise.** A typo, a hand edit, or a value
written by a newer version. Same narrow check. Sharko will not treat a value
it has never heard of as one it trusts.

### Only the addon labels are checked

**Self-managed connections.** Your repository says a person maintains this
connection. Sharko only ever puts addon labels on it and never touches its
credentials, so labels are the only thing Sharko has an opinion about. If
the Secret goes missing, Sharko will not create it — that is by design, and
it now says so.

**Adopted clusters.** The connection existed in your ArgoCD before Sharko
arrived, and Sharko came in as a guest. Same stance: addon labels only.

### Nothing is checked

**A connection another tool owns.** If the ownership label names something
other than Sharko, Sharko compares nothing and offers nothing. It tells you
who holds it and stops there.

---

## 4. The activity history lives in memory and is gone when Sharko restarts

Sharko records what happened — who registered a cluster, who added an addon,
what a background job did — into an in-memory list that holds the **last
1000 entries**. That size is fixed and cannot be configured.

**A restart loses all of it.** Every entry. Sharko does not write this
history to disk, to a database, or to a file on a volume.

Two things follow, and both matter:

- **The Activity page only ever covers the time since the pod last
  started.** So does the API that reads it. So does "last repaired" on the
  managed Secrets page. If Sharko restarted an hour ago, an hour is all the
  history there is.
- **Anything busier than 1000 recorded events since the restart has already
  lost its oldest entries**, restart or no restart.

**Do not treat this as a record of what happened.** If you have to be able
to answer "who changed this, and when" weeks later — for an incident review,
for an auditor, for a customer — Sharko cannot answer it today, and no
setting makes it answer it.

**There is no workaround inside Sharko right now.** Making this history
survive a restart is real, open work. It belongs with a wider question about
what else Sharko should remember across restarts, so it is not a small
change and we are not going to pretend it is close.

What you can do outside Sharko: keep your own record of every change from
the places that already keep one — your Git repository's commit and pull
request history, which covers every change Sharko makes to what runs on your
clusters, and your Kubernetes Events, which Sharko writes to. Neither is a
substitute for the full history, and both should be treated as partial.

---

## 5. Only one copy of Sharko can run. This is a hard limit, not a suggestion

**Run exactly one replica.** The chart ships `replicaCount: 1` and you must
leave it at 1.

Sharko keeps signed-in sessions in an in-memory map inside the process.
Nothing is shared between copies. If you run a second replica:

- A person signs in and gets a token from replica A. Their next request
  lands on replica B, which has never heard of that token, and they are
  thrown back to the sign-in page. Every request is a coin toss.
- The Activity page shows whatever the replica that answered happens to
  remember, so the same page shows different history depending on which
  replica served it.
- The background jobs that maintain cluster connections would run in both
  copies at once, against the same Kubernetes objects and the same Git
  repository.

**This means Sharko cannot be made highly available today**, and it cannot
be hosted on anything that starts more than one copy of a process for you.
We have tried; it does not work.

**What a normal restart does.** Any restart — an upgrade, a node drain, a
crash — signs everybody out and empties the activity history. People sign in
again. Nothing about your clusters or your repository is affected: your
addons keep running, because ArgoCD is what deploys them, and your
repository is where the actual state lives. Sharko coming back reads
everything it needs again.

Plan upgrades for a moment when signing everyone out is fine.

---

## 6. Reporting a security problem

**Please do not open a public GitHub issue for a security problem.** A public
report gives an attacker a head start on everyone who has Sharko installed.

Two private routes, both of which reach the lead maintainer:

- **GitHub's private reporting** — the Security tab on the repository,
  "Report a vulnerability". This opens a private advisory.
- **Email** — the address and the exact subject line to use are in
  [`SECURITY.md`](https://github.com/MoranWeissman/sharko/blob/main/SECURITY.md)
  at the root of the repository.

`SECURITY.md` is the full policy and it is the thing to read before you
report. It has the details this page does not repeat: what to put in a
report, what is in and out of range, and what happens after you send it. In
short: we aim to acknowledge within five working days and to have triaged
and rated the problem within ten working days after that. Those are the
targets of a pre-release project with one lead maintainer, and the policy
says so plainly rather than promising more.

Unless you ask us not to, you get the credit in the release notes.

---

## Where to go next

- [`SECURITY.md`](https://github.com/MoranWeissman/sharko/blob/main/SECURITY.md)
  — the full security policy, including which versions are supported
- [Security reference](operator/security.md) — headers, rate limiting,
  trusted proxies, and hardening for operators
- [How the activity history is kept](operator/audit-log.md)
- [Managing cluster connections yourself](operator/self-managed-connections.md)
- [Migrating off pasted credentials](operator/migrate-inline-credentials.md)
- [If you remove Sharko](operator/removing-sharko.md) — what keeps running
  and what stops
