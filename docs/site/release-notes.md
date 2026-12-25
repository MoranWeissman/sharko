# Release Notes

<!--
Format for v2.x release-notes entries:
## vX.Y.Z — <theme>
### Breaking changes
### What's new
### Removed
### Security
### Bug fixes

Each bullet: one-liner summary + (PR #N) link. Detailed body lives in
the PR. Append new releases at the TOP of the v2.x stream so the most
recent release is the first thing readers see.
-->

## v4.2.2 — Try Sharko with one Docker command, tested ArgoCD range is now v3.4 to v3.6

This is a small release after v4.2.1. There is nothing you must change before you upgrade, but check the ArgoCD note below.

### Things to know when you upgrade

- **The tested ArgoCD range changed. It is now v3.4 to v3.6. ArgoCD v3.3 is no longer in it.** Sharko may still work with v3.3, but it is not tested on it any more.

### What's new

- **Try Sharko with one Docker command.** Run `docker run --rm -p 127.0.0.1:8080:8080 ghcr.io/moranweissman/sharko:latest --demo`. Demo mode prints where to open Sharko and both logins. Before `latest` moves, the release now runs this command as a smoke test.
- **The Helm chart has a README, an icon and links.** They show on its Artifact Hub page.
- **The docs moved to `docs.sharko.dev`.** The old Read the Docs address still works and sends you to the same page on the new one, so saved links keep working. Links inside Sharko now use the new address. `sharko.dev` is now a small welcome page too.

### Security

- **UI dependency fixes.** `es-toolkit` and `parse5` are updated. Both are in the UI that ships. `postcss-selector-parser` is updated too, but it is only used to build the UI.
- **zlib 1.4-r0 in the image.** This fixes CVE-2026-4738 (Medium). The `sharko` program does not use zlib, so it was not affected.

## v4.2.1 — Starts on slow networks, live secrets stores, one store on the providers page

This is a fix release after v4.2.0. There is nothing you must change before you upgrade, but read the two notes below if you use `helm upgrade --reuse-values` or read `GET /api/v1/providers`.

### Things to know when you upgrade

- **`helm upgrade --reuse-values` does not add the new startup probe.** Helm keeps your old values and leaves out the new default `startupProbe`. Use `-f values.yaml` as the [upgrade page](operator/upgrading-and-rollback.md) says, or `--reset-then-reuse-values`.
- **`configured_provider.type` on `GET /api/v1/providers` now names the cluster-login store.** The add-on store is in the new `addon_secret_provider` field.

### Tested live

4.2.1 was installed and walked on two real Amazon EKS clusters with AWS Secrets Manager. Sharko had no access keys (EKS Pod Identity). The second cluster's login was read from AWS and ended Successful. Two add-ons were Synced and Healthy with pods running, an add-on secret was delivered from AWS, a pod restart came back clean, and a store switch worked without a restart.

### Bug fixes

- **Sharko opens its port before it checks catalog signatures.** Sharko used to check every signed catalog entry, one by one, before it answered anything. On a slow or blocked network that took minutes, the liveness probe killed the pod, and it never started. Now the check runs in the background after the port is open, with 4 at a time, at most two minutes in all. Each request has a 10 second limit: the requests for the trusted keys go to Sigstore's TUF mirror, and the signature downloads go to GitHub. If Sharko cannot get Sigstore's trusted keys, it does not try to download any signature. The Marketplace's **Signed only** box says **checking signatures** while the check runs. The warning for a failed download now has `stage` and `reason` fields in plain words, because Sharko never logs an error's own text. See [Signed catalog entries all show as not verified](operator/catalog-trust-root-unavailable.md).
- **The Helm chart has a startup probe.** It gives Sharko up to 3 minutes to start before Kubernetes restarts it. A healthy pod is not slowed down. Set `startupProbe: null` to turn it off. See [Probes](operator/configuration.md#probes).
- **Addon secrets reach your clusters on a fresh install without a restart.** The part of Sharko that delivers addon secrets used to start only if a secrets store was already chosen when Sharko started, and it kept using the store it started with. On a fresh install, every secret action answered "not running" until a restart, and choosing a new store in Settings did nothing until a restart. Inside a cluster it now always runs, uses the store chosen in Settings from its very next pass, and skips quietly while none is chosen. It also reads each cluster's login the way that cluster was registered, the same way the rest of Sharko does.
- **The Secrets Provider page shows one store's name beside that same store's status.** It used to show the addon secrets store's name next to the cluster login store's "Connected", so a store that was never checked could look connected. The card's Type and Status are now both about the store Sharko reads cluster logins from, and a separate line says where addon secret values come from. In the API, `GET /api/v1/providers` reports the addon secrets store on its own in a new `addon_secret_provider` field.

## v4.2.0 — Users that survive a rollback, a tested install path, and many fixes

Sharko is a server that manages add-ons (cert-manager, metrics-server and so on) on your Kubernetes clusters, on top of ArgoCD. You change things through pull requests in Git, and ArgoCD applies them.

Sharko no longer calls itself a technical preview. It is open source and ready to try. The [what we tested and current limits](technical-preview.md) page says what has been tested and what has not.

This is the first release after v4.1.0. There was no v4.1.1: its changes are in this release.

### Changes you must act on

Read this before you run `helm upgrade`. Always pass your values file with `-f`.

1. **If Sharko runs outside the namespace `sharko`, you keep cluster login Secrets in `sharko`, and you left the Kubernetes Secrets namespace empty, set it to `sharko` now.** An empty namespace used to mean `sharko`. It now means the namespace Sharko runs in. (#46)
2. **Users are now owned by Sharko.** On first start, Sharko makes the ConfigMap `<release>-auth-users` and the Secret `<release>-auth` and copies your users, roles and password hashes exactly once from the old objects. Nobody needs a new password. After that it never reads the old objects. The old ones stay, so `helm rollback` to 4.1.0 still starts, with the users and admin password 4.1.0 had; change the admin password again after such a rollback. `sharko reset-admin --secret` now defaults to `<release>-auth` (for example `sharko-auth`), not `sharko`. If you pass the name yourself, nothing changes. (#41)
3. **One ArgoCD namespace setting.** If ArgoCD is not in `argocd`, set `argocdNamespace`. These settings did nothing or only part of the job and are gone: `clusterTest.argocdNamespace`, `clusterRegSource.type`, `clusterRegSource.argocdNamespace`. Take them out of your values file. `rbac.argocdNamespace` and `SHARKO_ARGOCD_NAMESPACE` still work (the second gives one warning at startup); move to `argocdNamespace`. A default install behaves as before. See "Settings removed in 4.2.0" in the [upgrade page](operator/upgrading-and-rollback.md#settings-removed-in-420). (#41)
4. **Engine chart 0.5.0.** It takes `argocd.namespace`. If you pin the engine chart, move the pin. (#41)
5. **`encryption.existingSecret`** is new and optional. If you run Sharko under ArgoCD or another GitOps tool, set it to a Secret you make, holding the key. To move an install that already has a key, put the SAME key in your Secret first, or saved connections, personal tokens and AI settings are lost. Logins and API keys are hashes and survive. (#61)
6. **`ingress.blockMetrics`** is new, default `false`. Set it to `true` to keep `/metrics` off the Ingress. Many ingress-nginx installs refuse snippet annotations and would then refuse the whole Ingress; if yours does, use the other way in the install page. Prometheus scrapes the Service and is not affected. (#61)
7. **GitHub Enterprise Server is refused.** A GitHub connection whose host is not on github.com now gets a 400 with a plain sentence. Use github.com, Azure DevOps or Gitea. The provider name in the UI is now "GitHub (github.com)". (#61)
8. **AI notes are per user. Old shared notes are not loaded** for anyone. The notes file lives in the pod's `/tmp`, so a restart usually clears it anyway. Each user keeps at most 20 notes of up to 500 bytes. (#62)
9. **`get_pod_logs` needs the operator role.** A viewer's assistant can no longer read pod logs. (#62)
10. **Chat status codes changed.** No AI provider: 503. The provider refused the request: 502 with the provider's sentence. A script that read the old codes must read these. (#62)
11. **Going to an older version now asks first.** The server refuses a version below the catalog's without `confirm_downgrade` (400 `downgrade_needs_confirmation`). The CLI asks you to type `DOWNGRADE`, or takes `--allow-downgrade`; a dry run warns. The UI sends the typed answer for all-clusters moves, and a catalog edit asks too. Adding an add-on that is already in the catalog, at a lower version, does not ask yet. (#64)
12. **A script that runs `sharko add-clusters`, or add-to-catalog with `--enable-on`, needs `--yes`.** (#58)

13. **Upgrading only chosen clusters now cleans up like an all-clusters upgrade.** `sharko upgrade-addon --cluster`, the API, the UI box and the per-row button now also remove the settings the new chart dropped, and check the new chart's values schema before opening a PR. A refusal returns 422 and opens no PR. (#66)
14. **A setting leaves the shared global values file only when every cluster that stays on another version keeps the same value.** If Sharko cannot read something it needs, it removes nothing and says so. The same rule now protects clusters kept ahead during an all-clusters upgrade, and catalog edits. The CLI prints `Note:` lines naming the removed or kept settings. (#66)

Other changes you may notice: the last enabled admin cannot be removed (#47); `sharko connect` saves nothing when Git refuses the details (#47).

### What is new

- **ArgoCD can live in any namespace.** One Helm value, `argocdNamespace` (default `argocd`), is now read by the setup, the engine chart, the cluster checks and the cleanup of leftovers. Before, some parts used `argocd` whatever you set. If you run two ArgoCDs in one cluster, each needs its own `installationID` in its `argocd-cm`. (#41)
- **A broken cluster now shows as Unreachable**, with the reason, and the bell shows "Connection to NAME failed", one note per cluster. The note goes away when the cluster works again. Sharko checks each cluster every `clusterCheck.interval` (default 10 minutes, read-only). (#53)
- **Adopting several clusters at once opens one pull request** for all of them. Before, it opened one per cluster, and only the first could merge. (#49)
- **`sharko add-to-catalog` can pass settings and confirm.** New `--set key=value` (repeat it) and `--yes`. The API accepts `values` for each add-on, written to the cluster's values file in the same pull request. The Marketplace screen asks for each required value once you pick a cluster. The first command in the quick start failed for every new user before this. (#58)
- **Enable, disable and upgrade now record who asked.** The change goes through the service token with a `Co-authored-by:` line for the user, and the audit log shows that user (or `service` when no user can be named). (#52)
- **Settings screen shows "Saved"** after you save. Before, a full-screen spinner hid it. "Clear all configuration and start over" now also forgets the old connection's saved settings. (#60)
- **Kubernetes Secrets store keeps its namespace.** There is a Namespace (optional) box in Settings. An empty one means the namespace Sharko runs in. (#46)
- **`sharko connect test`** shows Git and ArgoCD results and exits with 1 on an error. `sharko connect` checks the details first and saves nothing if Git says no. (#47)
- **The AI assistant works on v4 repos.** Six read tools failed on a v4 repo; they now use the same services as the screens, so the assistant's numbers match the dashboard. (#62)
- **`make demo` works on a fresh clone.** It installs the UI packages when needed and stops with a clear sentence if the build fails. (#61)
- **New page "Check your install" and `make verify-install`** let you check your own install. (#63)

### Safer (security and data)

- **Upgrades keep chart settings safe.** When the new chart version no longer has a setting, Sharko removes it from `values/global/<addon>.yaml` if nobody changed it, and names it in a `Warning:` line if somebody did. Before, cert-manager 1.20 to 1.21 left settings the new chart refuses, and ArgoCD stopped with a comparison error while the CLI said done. This covers upgrades of all clusters, catalog edits and adding to the catalog. (#64)
- **Values schema check before the pull request.** Sharko checks the values file against the new chart's `values.schema.json`. If the chart refuses it, no pull request opens (422 `values_refused_by_chart_schema`). A schema that cannot be downloaded only adds a warning. (#64)
- **Going to an older version asks first.** See "Changes you must act on", point 11. This covers `upgrade-addon`, `upgrade-addons`, the batch API, the UI all-clusters move and the catalog edit. Adding an add-on that is already in the catalog, at a lower version, does not ask yet. (#64)
- **Users and passwords survive `helm rollback` and ArgoCD syncs.** Sharko now owns the users and password hashes itself. Before, a rollback could bring back an old admin password and drop newer users. (#41)
- **The last enabled admin cannot be deleted, switched off or demoted.** The answer is 409 with a plain sentence. (#47)
- **AI notes are now per user.** Before, every user's assistant shared one list, so a viewer could plant text in an admin's assistant. Notes are now tied to the signed-in user, quoted in the prompt as data and not instructions, and capped in size and count. (#62)
- **`get_pod_logs` is operator-only** in the assistant, because logs can hold secrets. A tool the model was not offered is refused. (#62)
- **Your own encryption key.** New chart value `encryption.existingSecret.{name,key}`. Under ArgoCD or any GitOps tool, the chart could make a new random key on every render and lock away every saved token. (#61)
- **`/metrics` can be kept off the internet.** New chart value `ingress.blockMetrics` (default off). The `/metrics` page has no login and lists cluster and add-on names. (#61)
- **GitHub Enterprise Server is refused clearly.** Sharko only talks to github.com, so a token for another host would have gone to the wrong place. Sharko now refuses it and sends the token nowhere. (#61)
- **Checks before a pull request.** Turning on an add-on whose secret value is missing now says which value is missing and opens no pull request. (#51)
- **Leftover Secrets are removed.** Switching an add-on off, or removing it from the catalog, deletes the Secret Sharko delivered for it. It only deletes Secrets with Sharko's own label, and never one another add-on still uses. (#54)
- **Updated dependencies:** BusyBox 1.37.0-r15 in the image (CVE-2026-140044) (#40), `golang.org/x/net` 0.64.0 (GO-2026-7052) and Go 1.26.12 (#41), `go-openapi/swag` 0.27.1 (CVE-2026-85280) (#55).

### Fixed

- A setup pull request closed without merging now fails the setup with a plain sentence. Before, the wizard waited 24 hours. (#45)
- An empty ArgoCD Namespace field stays empty, so the server's own setting is used. (#45)
- Gitea: an empty repo no longer shows a false certificate banner, and a wrong token now says so. Repo status gives honest reasons (`git_auth_failed`, `git_unreachable`). (#45)
- Removing an add-on from the catalog now also removes its entries from `cluster-addons/<cluster>.yaml`, in the same pull request. (#48)
- `sharko init` on another connection uses that connection's repo, base branch and pull request settings. `refresh-secrets` shows the server's sentence. (#47)
- The quick start's first add-on command works as written. (#58)
- Chat answers: no AI provider gives 503 with a clear sentence. A provider refusing the request (no credit, bad key) gives 502 with the provider's sentence. (#62)
- AI settings are read-only for people who are not admins. Turning AI off asks first. (#62)
- The Helm value `gitops.actions.enabled` now wins over a save in the UI. (#62)

### Docs

- **New page "What we tested, and how":** a plain table of what was run on real services and what was not. Azure DevOps was not tested live. (#65)
- Going down, removed settings, chart rules, real upgrade examples, an empty cluster list, Gitea in the hub, what uninstall leaves, the Refresh wait, the `argo login` context and wizard step 5 are now written down. (#64)
- Secrets an add-on makes for itself (for example the cert-manager webhook CA) stay after removal. The page now says how to find and delete them. (#59)
- How to point a Gitea webhook at ArgoCD. (#51)
- True text about GitHub Enterprise Server, Go and React versions, Discussions, the session token, the smallest ArgoCD policy, and how to get the CLI. (#61)
- Docs about the AI assistant (roles, write tools, notes) now match the code. (#62)
- Videos lists include YouTube episodes 4 and 5. (#39)
- Docs commands are now tested: see "What is tested". (#63)

### What is tested

From this release on, a release is gated by an install-and-use suite that runs the release candidate on a kind cluster, the way the docs tell a new user to do it. It checks what the user sees (API answers, CLI text, screen text, ArgoCD state and running pods), not just that a command ran. (#63) The page "What we tested, and how" lists what was and was not run on real services. (#65)

- **Core path:** ArgoCD from upstream at a pinned version, Sharko from the chart, first-run setup, an in-cluster Gitea, registering clusters, adding well-known add-ons, turning them on for one and for many clusters, waiting for Synced and Healthy, changing values, upgrading and downgrading, switching off and removing with leftovers checked, removing a cluster, users, roles, API keys, and a restart.
- **The docs are the test:** the commands in the docs are taken from marked blocks (34 of them) and run. A docs change that breaks the path fails the suite. Fast checks also confirm that the ArgoCD range sentence matches the tested range, and that every docs command that needs `--yes` has it.
- **Upgrade and rollback:** `helm upgrade` from the previous release, then rollback, with users and keys kept.
- **Setup wizard:** a browser (Playwright) pass.
- **Variants:** ArgoCD in a namespace called `gitops` (it ends by checking that `argocd` does not exist), the oldest tested ArgoCD minor line, and GitHub when a token is set.
- **Today's status:** the default run blocks the release. The variant runs report only (nightly, and on a pull request with the `install-variants` label); they are meant to become blocking after 3 green nightly runs.
- Failure logs are cleaned of secrets. A live run found the first admin password in copied pod logs; that is fixed and tested. (#63)
- It found real bugs before release: the missing "Saved" message (#60), the quick start command (#58), and leftover cluster entries (#48).
- Not tested: real AI model answers (the test key's account had no credit). (#62)

Kind CI jobs also got higher inotify limits so ArgoCD no longer times out on runners (#50, #56), the chart signing step retries and signs an already published chart that has no signature (#43, #44), and the e2e suite stubs the engine chart check so an unreleased engine version does not fail init (#42).

You can check your own install with `make verify-install`; see "Check your install" in the docs. (#63)

## v4.1.0 — Fixes from the test walks

**Sharko v4 is a technical preview. Do not use Sharko in production.**

### Changes you must act on

- **If your chart repositories live inside your own network, set `chartRepos.allowPrivateNetworks: true` in the Helm values.** Sharko now refuses a chart repository address that points into a private network (`10.x`, `172.16.x`, `192.168.x`, `100.64.x`). A chart repository that runs inside the cluster counts too. Sharko checks every chart repository address in the catalog, not only the ones someone types, so without the value it cannot read such a repository for an upgrade, the changelog, the values editor, the list of versions, the daily check for new versions, or the security notes. Until you set the value, adding such an add-on answers `422` with the code `chart_repo_address_blocked`. With the value set, only operators and admins may type such an address, and the reads for the catalog work for every user.
- **If an extra catalog source is on `100.64.0.0/10`, on one of the cloud machine addresses (`168.63.129.16`, `100.100.100.200`), or is written as an IPv6 address with a private IPv4 address inside it, Sharko now refuses it, at startup and before every download.** Such a source stops Sharko at startup. If the source is in `SHARKO_CATALOG_URLS` and is meant to be on a private network, set `SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true`. If the source is in the catalog sources file, that setting does not help, because the file always keeps the check on. Take the source out of the file, or delete the file and list every source in `SHARKO_CATALOG_URLS`. While the file exists, Sharko does not read `SHARKO_CATALOG_URLS`.
- **Resetting a user's password now turns off that user's API keys.** If a pipeline uses a key that belongs to the user, it stops working after the reset. Add `--keep-api-keys` to `sharko user reset-password` to keep the keys working.
- **`sharko add-clusters` now always asks before it registers, and a script must say `--yes`.** Before, the command registered at once and asked nothing. Now it asks "yes or no" first. If there is no terminal to ask on (a script, a pipeline, or `echo y | sharko add-clusters ...`), it cannot ask, so it stops with an error and changes nothing. Feeding it a `y` through a pipe does not count as an answer. Add `--yes` to go ahead without asking, or `--dry-run` to only check. A script that used to call the command with no flag must add `--yes`.
- **A user who must pick a new password gets `403` with the code `must_change_password` on every call** until the new password is set. A script that logs in as such a user must change the password first (`sharko user passwd`). An API key is not affected.
- **If you upgrade from 4.0.x and `admin` still uses the password Sharko made, Sharko asks for a new one at the next admin login.** Until the new password is set, a script that logs in as `admin` gets the `403` above. Sharko finds this out from the Secret `sharko-initial-admin-secret`. If that Secret is gone (you deleted it, or set `bootstrapAdmin.writeInitialSecret: false`), Sharko cannot tell, so change the password yourself with `sharko user passwd`.
- **A plain label that you put by hand on a cluster's ArgoCD Secret is taken off.** This is about a cluster Secret that Sharko manages: Git is the truth for its plain labels. The next time Sharko writes this cluster's labels, it takes off a plain label that Git does not name, also with self-heal off. If you want the label to stay, put it in Git.
- **`connection.argocd.publicURL` must start with `https://` or `http://`.** `helm install` and `helm upgrade` now stop with an error when the value is set without one. Add `https://` in front.
- **A field was renamed.** In the managed secrets answer (`GET /api/v1/system/managed-secrets`), `self_heals` is now `puts_back_on_its_own`. The old name is still sent next to it, with the same value, for this version. It will be removed later. Read the new one.

### What you will notice first

- **The first password must be changed.** The first time you log in with the generated admin password, Sharko asks you to pick a new one before anything else. When you have, the first password stops working and Sharko deletes the Secret that held it. Until then, the password is also kept in the Secret `sharko-initial-admin-secret`, and it stays in the log of the first pod that printed it. A new or reset user picks their own password at the first login too.
- **`sharko version` on a build from main** says the number of the last release, then `-dev+` and the commit (`<release>-dev+<commit>`), so it no longer looks like the release. A release build says the plain number.

### New Helm values

- `chartRepos.allowPrivateNetworks`: `true` lets operators and admins add add-ons from chart repositories inside your own network, and lets Sharko read the charts of the catalog from there for every user. The default is `false`. The chart refuses any value that is not `true` or `false`.
- `catalog.urlsSecret.name` and `catalog.urlsSecret.key`: put your third-party catalog addresses in a Secret you make, and name it here. The addresses can carry a token, so the chart does not take them as a plain value.
- `connection.argocd.publicURL`: the address you open ArgoCD at in a browser, starting with `https://` or `http://`. Used only for the "View in ArgoCD" links. Leave it empty and the links are not shown.
- The chart now ships `values.schema.json`. Helm checks your values on install, upgrade, lint and template, and stops on a wrong AI provider, AI switched on with no provider, or a `chartRepos.allowPrivateNetworks` that is not `true` or `false`.
- The chart's Role now gives `create` and `patch` on Events, so repeat events are no longer refused.

### Answers that changed

- Asking for an upgrade check of an add-on that is not in the catalog answers `404` with the code `not_in_catalog`. It used to answer `500` or `502`.
- Asking for the AI upgrade summary while AI is off answers `409` with the code `ai_not_configured`. It used to answer `500` or `502`.
- `POST /api/v1/upgrade/check` and `POST /api/v1/upgrade/ai-summary` answer `400` with the code `version_not_found` for a version that the chart repository does not list. They used to answer `500`.
- The upgrade check and its AI summary have role actions of their own, `upgrade.check` and `upgrade.ai-summary`. Every logged-in user can still run them.
- Deleting a connection that does not exist answers `404`.
- Asking for a user that does not exist answers `404`.
- Making a user whose name differs from an existing user only in capitals (for example `admin2` and `ADMIN2`) answers `400`.
- A password reset or a user delete that stops half way answers with a plain sentence that names the API keys it already turned off, and with a `request_id`.
- An un-adopt that did not happen answers `502`, or `409` when another removal of the same cluster still waits in its pull request. It used to answer `200`.
- When an un-adopt stops before it changes anything, its `502` answer now says in a plain sentence whether Git or the cluster's ArgoCD connection could not be read, with a `request_id`, and a `cause` only where it is safe. It used to send the raw error text.
- When an un-adopt's pull request is merged but Sharko cannot take its marks off the cluster's ArgoCD connection, the `message` and `error` fields now name the kind of failure in Sharko's own words instead of Kubernetes' error text.
- When a cluster is already gone from Git, an un-adopt opens no pull request. If Sharko then cannot take its marks off the cluster's ArgoCD connection, the `message` field now says that no pull request was needed. It used to say that the pull request was merged.
- When the Git side of a take over is done but Sharko cannot take ownership of the cluster's ArgoCD connection, the `207` message now names the kind of failure in Sharko's own words (not allowed, changed by something else, not there, no answer in time, or another failure) instead of Kubernetes' error text. The server log line for that request id names the type of the error, not its text.
- When removing a cluster, registering one, turning an add-on on or off for a cluster, adopting a cluster or un-adopting one fails in Git or on the cluster, the answer now names the step that failed and the kind of failure in Sharko's own words, for example that the Git host did not accept Sharko's Git token, or that Kubernetes did not let Sharko read the cluster's ArgoCD connection. The take over checks and the un-adopt `detail` field do the same. They used to send the Git host's or Kubernetes' own error text. Sharko does not write that text to the server log either. The server log line for the request id names the step and the type of the error. No field name or status code changed.
- Every other answer that sent the raw error of Git, Kubernetes, ArgoCD, a chart repository, the AI provider or the secrets store now says in Sharko's own words which step failed, and why where Sharko can tell. This covers, for example, the engine upgrade, the v3 to v4 migration, saving dashboards, the AI test, the observability overview and changing a cluster's secret path. When a file is not valid, the answer names the file but no longer quotes its lines. The server log line with the `request_id` names the step and the type of the error, not its text. The `cause` field no longer carries Kubernetes' own message. It names only the kind of refusal, for example `kubernetes rejected the request (reason: Forbidden)`. No field name or status code changed.
- `identity_arn` in `GET /api/v1/system/capabilities` is sent to admins only, because it holds the AWS account number. Everyone else still learns whether Sharko has an AWS identity.
- Signing in is limited to 5 failed tries a minute, and only failed tries count. The `429` text is now `too many failed login attempts, please try again later`.
- Pull requests that a logged-in user opens now record that user. They used to record `system`.
- `GET /api/v1/prs/merged` answers `502` with the code `pr_provider_unreachable` when Sharko could not read the merged pull requests from your Git provider, or `429` when the Git provider says Sharko asked too often. It used to answer `500` with the Git provider's own error text, which could carry the repository token.
- The pull request list, when you do not ask for a status, now also shows the merged or closed ones where Sharko gave up on the work after the merge, for 30 days. The UI marks them **Not finished**.
- When ArgoCD answers with an error, for example `404` or `500`, Sharko now says that ArgoCD answered with an error. It used to say that it could not reach ArgoCD. The connection test gives the new code `ERR_ANSWERED_WITH_ERROR`, and the cluster and fleet answers give `answered_with_error` as the reason.
- On init, the cluster test and remove add-on, a request body that Sharko cannot read answers `400` with a plain sentence, for example `request body is not valid JSON`. These calls used to go on as if the body were empty.
- When Sharko checks an address before it reads from it (chart repositories, the security notes and the AI web search), `100.64.0.0/10` now counts as a private network, and an inside address written another way (NAT64, 6to4 or `::a.b.c.d`) is refused the same as the address itself.
- A blank `catalog.yaml` gets one plain sentence everywhere, also on the upgrade of one cluster and on the changelog. The changelog answers `422` with the code `empty_catalog_file`. It used to answer `500`.
- `GET /api/v1/addons/{name}/values` answers `200` with empty values for an add-on in the catalog that has no global values file. It used to answer `500`.
- An upgrade that meets a cluster file that is not valid answers `422` with the code `cluster_file_invalid`, and the sentence names the file.
- `PATCH /api/v1/catalog/addons/{name}` that asks for what the entry already has answers `400` with the code `nothing_to_change` and opens no pull request. It used to open an empty one.
- When Kubernetes does not let Sharko read `argocd-cm`, `GET /api/v1/argocd/resource-exclusions` now names the ArgoCD namespace where Sharko's service account must be allowed to read ConfigMaps. It used to point at Sharko's own namespace.
- When `sharko-engine.yaml` in Git is not valid, or holds a resource other than an Application or an AppProject, finishing the migration and the first-run setup now say what is wrong with the file. Finishing the migration used to say that Sharko could not get an answer from ArgoCD, and the setup named `root-app.yaml`, a file a v4 repo does not have.
- When a migration is merged straight away but Sharko cannot finish the ArgoCD side, the warning now names the step that failed in Sharko's own words. It used to carry the error text of Kubernetes or ArgoCD.
- Removing an add-on from the catalog first checks which clusters use it. When a cluster file in `cluster-addons/` is not valid, `DELETE /api/v1/catalog/addons/{name}` now answers `422` with the code `cluster_file_invalid`, and the sentence names the file. When Git does not give a cluster file back, the `502` answer names the file and says that nothing was changed. Both used to say that Sharko could not make the change in Git. The preview and the impact report answer the same way.
- When `catalog.yaml` in Git is not valid, turning an add-on on for a cluster and changing a cluster's add-ons now say that the file is not valid. They used to say that Sharko could not read the file.
- When the chart registry gives a token address that is not a valid address, the first-run setup now says so in plain words. It used to quote the address and the error of the address reader.
- When Sharko could not read the add-on catalog from Git, `PATCH /api/v1/addons/{name}` now answers `502`. It used to answer `404`, as if the add-on were not in the catalog. An add-on that is not in the catalog still gets `404`, and `POST /api/v1/addons` for an add-on that is already in it still gets `409`. The words of a Git error no longer pick these answers.
- When Sharko refuses an extra catalog source at startup, the message now names every kind of address that Sharko does not read from: the machine itself, a private network, a link-local address, a cloud machine address, an empty address or multicast. It used to call every refused address private, loopback or link-local, which was wrong for a cloud machine address or a multicast address.
- `DELETE /api/v1/clusters/{name}` (and `sharko remove-cluster --cleanup`) with a cleanup value that is not `all`, `git` or `none` now answers `400` with the sentence `invalid cleanup scope "<value>": must be all, git, or none`. Sharko checks the value before it does any removal work. It used to answer `502`.

### Signing in and users

- Wrong passwords sent at the same moment now stop at 5 a minute for each address, the same as wrong passwords sent one by one.
- The login limit forgets an address once its minute has passed, so the list no longer grows without end.
- An `X-Sharko-User` header that a client sends is ignored on every path, also on the paths that need no login.
- The first admin is still asked for a new password when Sharko's first save of that request fails.
- A user name with accented letters is no longer called too long when it has 63 letters or fewer.
- A new user no longer gets the GitHub token of an earlier user with the same name whose delete stopped half way.
- When Sharko saves a new user but then cannot tell whether the save landed, the `500` answer says so, and says to reset that user's password if they are in the user list. It used to say that Sharko could not save the user, and a second try then said the user already exists.
- The key table on the **Users** page updates after a password reset or a user delete.

### Clusters and connections

- On a v4 repo, when Sharko cannot read a cluster's add-on file in Git, it now leaves all of that cluster's labels alone on that check, even with self-heal on, and records the check as `skipped`. The cluster page shows that check as **Skipped**. Before, self-heal could take every add-on label off, and ArgoCD then removed the add-ons.
- Settings, Connection has a **Git provider** field (work it out from the address, GitHub, or Gitea).
- A cluster that is already registered is skipped when you add clusters from the secrets store.
- When adopting a cluster or taking ownership of it did not finish, the cluster page and `sharko list-clusters` say so and show the way to finish it.
- When a cluster name clashes with an older adopt or take ownership that did not finish, Sharko says it may be either one, and how to get out of each.
- The cluster page says **Take ownership** everywhere, and an adopt never says take over. The CLI command is still `sharko takeover`.
- When you tick **Keep this cluster's connection in ArgoCD**, the remove window says the connection stays and only Sharko's label comes off.
- The second **Connection managed by** choice is now called **Me, or ArgoCD already has it**.
- The remove screen says that Sharko never deletes the login from AWS Secrets Manager, and names the secret.
- On EKS, a 401 now points at the missing access entry.
- Changing a cluster's secret path later opens a pull request called `<commit prefix> change the secret name for cluster <name>`, and the dry run shows the same title.
- When an adopt stops part way, its error field says what kind of failure it was, not Kubernetes' own words.
- A check that is green but still asks you to do something shows its **What to do** line.
- Sharko forgets the token-renewal trouble of a cluster you took out of Git.
- The record of a failed fetch of a cluster's credentials no longer points at a request id that it does not have.
- **The dry run of a cluster register now warns when the cluster's secret is not in the secrets store.** `sharko add-cluster --dry-run` (and `POST /api/v1/clusters` with `dry_run`) said success and nothing else in that case. It now adds this warning: `The secret "<name>" is not in your secrets store. Registering this cluster would still work, but the connection test will say the login is missing until that secret exists.` The status stays success. The CLI prints the warning as `WARNING: ...` and still exits zero. The warning only shows when Sharko looked for the secret and it is not there. It does not show when Sharko could not read the secrets store, when no secrets store is set up, or when the cluster is self-managed. The real (not dry) register is unchanged.

### Upgrades

- An upgrade for all clusters never moves a cluster down. A cluster that runs a newer version is left alone and named.
- A version that the chart does not list is refused with a clear message. An unreadable catalog gives `catalog_unreadable`. On the upgrade for all clusters, that is a `502` with one plain sentence, not the error of the YAML reader.
- Other upgrade failures no longer send the raw error text, which could carry what the Git host sent back. The server log line for that request id names the type of the error, not its text.
- When a catalog removal is merged straight away, its warning says that the other open pull request may not merge now, and the add-on page stays open to show it under **Something to check**.
- Long release notes are no longer cut in the middle of a character.
- The upgrades guide shows the version of a cluster that is ahead, the way Sharko writes it.

### Dashboard

- The Dashboard no longer says **No open issues** or **all on version** when Sharko could not check. It says `Sharko cannot check for issues right now.`, `checking...` or `could not check` instead.
- An add-on that ArgoCD reports with an error, for example because it cannot load the version, counts as an issue at once, whatever its health. The **Issues** box and the **could not load** tile always agree.
- Apps that went bad in the last few minutes, or since you opened the page, are named in the **Issues** box as **may have a problem, Sharko checks again in a few minutes**. Apps that report no status are named there too. Neither hides behind **No open issues**. Apps whose health is fine but whose version could not load say **need a look**, not **unhealthy**.
- An app with two ArgoCD conditions is counted by its error condition, not by whichever condition ArgoCD listed first.
- The ArgoCD banner on the Dashboard now shows when Sharko could not read from ArgoCD. When ArgoCD refused the token, the note about the token shows instead.
- The note that Sharko's own connection checks are not counted in the add-on apps tile now opens with touch or the keyboard too.

### CLI and API

- New command: `sharko user passwd` changes your own password. Every other place where you were logged in is logged out.
- `sharko pr list --status` takes `finishing` too. The list says `finishing` while Sharko still does the work after a merge. When Sharko gave up on that work, the list says the pull request was merged but the work after it kept failing, and the API sends `finish_gave_up: true`.
- When an un-adopt did not happen, `sharko unadopt-cluster` prints why and exits with a non-zero code.
- `sharko add-addon` and `sharko configure-addon` keep the pull request link when the server wraps its answer, and print the note about the shared Git credential.
- `sharko reset-admin` now logs `admin` out everywhere within 30 seconds.
- `sharko reset-admin` no longer deletes or changes a `sharko-initial-admin-secret` that you made yourself, and it still shows the new password when it cannot write that Secret. After the reset and the new password, Sharko deletes `sharko-initial-admin-secret` also when the installer chose the password.
- Renewing an API key in the UI asks how long it should run (30, 90, 180 or 365 days, counted from today).
- Errors with a status of 500 or higher carry a `request_id`, and the server log line for the error carries the same one, so you can find it.
- A wrong method answers `405` with an `Allow` header, and the header lists `HEAD` and `OPTIONS` too. A bad `page` or `per_page` answers `400`.
- The checks that use POST (the connection, secrets provider and AI tests, the secret check, the upgrade check, and a cluster's diagnose and doctor checks) are limited to 60 a minute, apart from the 30 changes a minute. A `DELETE`, `PUT` or `PATCH` on a cluster or a connection always counts as a change.
- New error codes: `ERR_AWS_LOGIN_REFUSED`, `ERR_UPSTREAM_RATE_LIMIT`, `ERR_UNKNOWN_CLUSTER`.
- The API description says version 4.0 and names no fixed host.

### Fixes

- The pod-log path for the first password was broken before this version, so it found only the user name. It is fixed.
- When the public ArgoCD address cannot be used, Sharko logs one warning that says why. It used to drop the address without a word.
- A preview is written in the activity list as a preview (for example `addon_upgrade_checked`), not as the real change. An un-adopt preview says nothing changed, and so does a failed un-adopt.
- A wrong method or an unknown `/api/v1/` path no longer writes a row in the activity list.
- A credentials test that was turned away early keeps its own name in the activity list.
- These finish even when the browser tab closes: removing a cluster or an add-on, the catalog writes, the values edits, writing the AI notes or turning them off, the engine pin upgrade and the repo migration.
- When registering or removing a cluster fails with `502`, the answer no longer passes on the raw error text. It is cleaned the same way as the other answers.
- The pull request list, the read of one pull request and its delete no longer put the error's own words in their answer.
- The AI web search refuses inside addresses and reads at most 1 MB of an answer.
- The address check for extra catalog sources (`SHARKO_CATALOG_URLS` and the catalog sources file, at startup and before every download and redirect) now reads an IPv4 address written inside an IPv6 address (NAT64, 6to4, `::a.b.c.d`). It also refuses `100.64.0.0/10` and the cloud machine addresses, the same as the chart repository check. `SHARKO_CATALOG_URLS_ALLOW_PRIVATE=true` still turns it off for `SHARKO_CATALOG_URLS` only. The catalog sources file always keeps the check on.
- The check on the AI address refuses a link-local or cloud machine address written inside an IPv6 address, for example `64:ff9b::a9fe:a9fe`. Local and private addresses stay allowed in every form, except the local NAT64 range `64:ff9b:1::/48`, which is refused, because Sharko cannot tell which IPv4 address it leads to.
- Only the tag `v<version>` on the commit makes a release build. Another tag on the same commit no longer does.
- The dev scripts no longer print the admin password, and their `export` lines are quoted.
- The dev scripts keep login and GitHub tokens off curl's command line.
- The dev scripts keep a new admin password whose change got no answer, and try it at the next login.
- `source scripts/dev-rebuild.sh` works from zsh.
- Many screen words were made plainer. See the user guide pages for each.
- **The newest credential check wins.** Before, the check that finished last was saved, even when it had started earlier. An old "Sharko can't read the login" note could stay on the bell after a newer check said the login was fine. Now each check remembers when it started, and an older result that finishes late is dropped.
- **The cluster page counts add-ons that are still deploying.** The page showed Addons 0 and All Addons 0 while a row in the table said Deploying. There is now a Deploying tile and filter, and deploying add-ons count in All Addons.
- **Sharko's own connection check app is no longer listed in a cluster's Config tab.** It was shown there as an add-on you could set values for. It still shows in the cluster's add-on table.
- **The left menu box now uses dark colours in dark mode.** On the cluster, add-on and Settings pages it stayed light blue with grey labels. Light mode is unchanged.

### Security

- **Updated libraries in the Sharko server (Go).** `go.opentelemetry.io/otel`, `otel/trace` and `otel/metric` from v1.44.0 to v1.47.0, and the new `otel/log` v1.47.0 that this version of otel needs. The Go tools also moved `go-logr/logr` from v1.4.3 to v1.4.4 and `go.yaml.in/yaml/v3` from v3.0.4 to v3.0.5. All are release versions.
- **Updated a library used only by tests (not shipped).** `github.com/go-jose/go-jose/v4` from v4.1.4 to v4.1.9. Only the tests of the catalog signing code use it. It is not in the Sharko server.
- **Updated build tools for the web page (not shipped).** These are used only while the web page is built and tested, and they are not part of what users get. `undici` from 7.30.0 to 7.30.2 (through `jsdom` 29.0.0 to 29.1.1), `minimatch` from 10.2.6 to 11.0.10 (through `eslint` 10.8.1 to 10.16.0 and `typescript-eslint` 8.66.0 to 8.74.0), `cross-spawn` from 7.0.6 to 7.1.2, and `zod` from 4.4.3 to 4.6.7.
- These updates close every Dependabot alert that was open. There are no known open security alerts on the code that ships: the Go vulnerability check finds nothing reachable from the code, and the audit of the web page packages finds nothing.

## v4.0.8 — Clearer first-run steps, a kind walkthrough, and true text in the cluster screens

**Status:** a patch in the v4 code line. Which versions have been
released, which one is the latest, and what each one published are all listed on
[the releases page](https://github.com/MoranWeissman/sharko/releases) — read it
there rather than here, because a sentence on this page can only describe the day
somebody wrote it.

**Sharko v4 is a technical preview. Do not use Sharko in production.**
See the [v3.0.0 entry](#v300-first-public-release) below.

### What changed

- **The first-run guide now shows how to make the ArgoCD token, from the
  start.** It explains how to create the `sharko` account in ArgoCD and how to
  log in with the `argocd` tool's own port forward. A plain `kubectl
  port-forward` can drop on a kind cluster and make the login fail, so the guide
  no longer uses one. After that it shows how to make the token. The quick
  start, the connections page and the page about an expired ArgoCD token point
  to the same steps.
- **New page: "Try it on your laptop with kind".** It builds two small clusters
  in Docker, one where ArgoCD and Sharko run and one that Sharko registers. It
  goes from install to a registered cluster, and it ends with how to clean up.
  The install and quick start pages link to it.
- **The text in the Register New Cluster window is now true.** It used to say
  the connection details are optional and to pick "one of the three options",
  which did not match the screen. It now says the details under Advanced
  settings are optional, and to choose one of the options in the list.
- **The empty Clusters page now says what to do.** With no clusters, it says
  "No clusters are registered yet. Click Add Cluster to register your first
  one." If you set a filter that hides every cluster, it still says that no
  managed clusters match the filters.

### Upgrade note

Nothing to change when you upgrade. There are no config changes. Upgrade the
same way as for any patch.

## v4.0.7 — Safer kubeconfigs, a more reliable ArgoCD connection, and fixes found while recording a real install

**Status:** a patch in the v4 code line. Which versions have been
released, which one is the latest, and what each one published are all listed on
[the releases page](https://github.com/MoranWeissman/sharko/releases) — read it
there rather than here, because a sentence on this page can only describe the day
somebody wrote it.

**Sharko v4 is a technical preview. Do not use Sharko in production.**
See the [v3.0.0 entry](#v300-first-public-release) below.

### What changed

- **Sharko now refuses kubeconfig fields that make it read a file or run a
  program inside its own pod.** Before, a kubeconfig with `tokenFile` that
  pointed at Sharko's own ServiceAccount token made Sharko send that token to
  the server named in the kubeconfig, and save it in ArgoCD. Sharko now refuses
  `tokenFile`, a client certificate, a client key or a CA given as a file path,
  `exec`, and `auth-provider`. This applies to a pasted kubeconfig and to
  kubeconfigs stored in Kubernetes Secrets or AWS Secrets Manager. A bearer
  token or a client certificate written inline in the kubeconfig still works.
  A refused kubeconfig answers with a plain sentence and a 400 error. A refused
  stored kubeconfig no longer turns quietly into a register with no
  credentials. The Add Cluster dialog and the cluster guide now say which
  kubeconfig forms work, and what to do if yours uses `tokenFile`, `exec` or
  `auth-provider` (create a token with `kubectl create token`).
- **Sharko finds the https address of a normal ArgoCD install.** An ArgoCD with
  TLS on, a certificate it signed itself, and http that redirects to https used
  to make Sharko fall back to http. Sharko now finds the https address. It never
  follows a redirect that switches between http and https. It checks a plain
  http address without a token first, so the ArgoCD token is never sent over
  plain http. TLS checks stay on unless you tick "Skip TLS certificate
  verification".
- **Clear sentences for ArgoCD address and certificate problems.** An ArgoCD
  certificate Sharko does not trust now gets one plain sentence that says what
  to do. So do "this http address needs https" and "this https address sends
  you to http". The setup wizard no longer changes an https address to http.
  When the Git address cannot be read, the ArgoCD check now says "not tested"
  instead of "ok".
- **Setting up the ArgoCD repository again with a changed setting now works.**
  ArgoCD ignored the "update if it exists" flag because Sharko sent it in the
  wrong place. An error from this call also no longer shows the repository
  address with its password.
- **Changing one setup field clears only its own test result.** Changing a Git
  field clears only the Git result. Changing an ArgoCD field clears only the
  ArgoCD result. Changing the secrets provider keeps both.
- **The Register New Cluster dialog keeps its buttons on screen.** After a
  preview, a long line no longer makes the dialog wider than the window. Cancel,
  Preview and Register stay visible, and only the middle part scrolls. Eight
  other dialogs got the same fix, so they keep their buttons at 125% zoom
  (the Remove Cluster preview was cut off before). The Prefix field is hidden
  for Kubernetes Secrets, because it does nothing there.
- **A preview of a brand-new file shows it as all added lines.** It shows
  `@@ -0,0 +1,N @@` with the action "create". A dry run of an addon change now
  gives the same answer as the real run, and only a real "file not found"
  counts as a missing file.
- **User names have one rule everywhere.** Letters, numbers, dots, dashes and
  underscores, with no spaces. The API, the UI and the CLI show the same
  sentence. Users that already exist keep working.
- **Creating or deleting a user can no longer leave a half-finished user.** The
  password is saved first and the user second. Sharko reads fresh data and
  retries, so a lost reply no longer leaves a user with no password. Deleting a
  user now also removes the saved GitHub token. When saving fails, create,
  update, reset password and change password answer with a 500 error. Bad input
  still gets 400 or 401.
- **Docs:** the first-run guide now shows the real Kubernetes Secrets setup, the
  real "Set Up & Auto-Merge" and "Set Up (Manual PR Review)" buttons, and what
  the ArgoCD account needs. The security page lists the smallest ArgoCD policy
  for the sharko account. The ArgoCD install page has a test-setup option
  (`server.insecure`) and says when Skip TLS is fine (test setups only). The
  secrets provider and ArgoCD troubleshooting pages were brought up to date.

### Upgrade note

Nothing to change when you upgrade. If a cluster you registered uses a stored
kubeconfig with `tokenFile`, a file path for a certificate, `exec` or
`auth-provider`, Sharko now refuses it. Replace it with a kubeconfig that holds
a bearer token or an inline client certificate.

## v4.0.6 — Previews write nothing on your clusters, safer previews, demo fixed

**Status:** a patch in the v4 code line. Which versions have been
released, which one is the latest, and what each one published are all listed on
[the releases page](https://github.com/MoranWeissman/sharko/releases) — read it
there rather than here, because a sentence on this page can only describe the day
somebody wrote it.

**Sharko v4 is a technical preview. Do not use Sharko in production.**
See the [v3.0.0 entry](#v300-first-public-release) below.

### What changed

- **Previewing register or adopt a cluster now only reads from the cluster,
  and says write access was not checked.** A preview used to run the full
  connection check before the dry-run exit, so it created the sharko-test
  namespace and wrote a test Secret on the cluster. The namespace was never
  removed. A preview now runs Stage1Preview, which reads the version and checks
  the test namespace and writes nothing. The write steps come back skipped, and
  the result says "Write access was not checked because this is a preview."
- **Test connection removes the test Secret, and the test namespace if it made
  it.** A real register and adopt and the doctor still run the full check.
  Afterwards Sharko removes the test Secret, and the test namespace only if it
  created it in this same run. A namespace that was already there is never
  deleted. A namespace Sharko creates carries the managed-by=sharko label. If
  the test namespace is still being deleted, the check waits for it to go away,
  so a Test followed quickly by a register does not fail.
- **The search for leftover addon secrets looks only in namespaces the catalog
  names now or named before.** The leftover-secret scan listed Secrets across
  all namespaces on every spoke, every 5 minutes. The cluster secrets list did
  the same in production. Both needed a cluster-wide "list secrets" right,
  which lets Sharko read every Secret on the cluster. Both now list only in the
  namespaces Sharko could have written an addon secret to: every namespace the
  catalog's push definitions name, plus a per-cluster record of the namespaces
  earlier passes saw. The record is what still finds the secret of an addon
  removed from the catalog. The record is kept in the hub ConfigMap
  `sharko-addon-secret-namespaces` in Sharko's namespace, so a restart does not
  lose it when Sharko runs in a cluster. A cluster with no namespace to look in is not contacted. The example
  spoke RBAC no longer needs cluster-wide list on Secrets; list moves into each
  addon namespace Role.
- **The preview diff shows the real changed lines with context.** The dry-run
  preview printed a removed line only when that line was nowhere in the new
  file, and an added line only when it was nowhere in the old file. So enabling
  an addon showed "+    datadog:" with nothing under it, because "enabled:
  true" already existed under other addons. The preview is now a real in-order
  line diff in the normal unified format (@@ hunk headers, three unchanged lines
  of context), matching GNU diff -u.
- **A values file with only comments no longer shows `null`.** Values files
  were parsed and printed back out to hide secrets. A file with only comments
  (like the two-line stub Sharko writes for a new cluster values file) came out
  as "null". An empty or comments-only file now shows no lines. Comments are
  removed before they are shown, since a comment can hold anything (an old
  password, a pasted token) and the key-based redaction cannot see inside it.
  The exception is the comment lines Sharko writes itself when it creates a
  values file: they are kept only when they match, exactly, what Sharko would
  write for that path.
- **Secret values are hidden for many more key names, and files Sharko doesn't
  know are hidden by default.** Preview diffs printed many secret values in
  clear. The old key check only knew a few exact names and the endings _token,
  _password, _secret and _key, so adminPassword, clientSecret, secretKey,
  accessKey, appKey, client-secret, api-key, apiKeyValue, "db.password" and the
  map under "secret:" all showed. Now a key is secret if, lowercased and with
  "_", "-", "." and spaces dropped, it holds any of: password, passwd, secret,
  token, apikey, accesskey, secretkey, privatekey, appkey, clientkey, keydata,
  credential, auth, bearer, kubeconfig, certdata, connectionstring, dsn; or
  ends in camel-case "Key", "-key" or ".key"; or any dot part of a dotted key
  does. The whole value under a secret key (map or list too) becomes
  <redacted>. Paths are cleaned first, and only files Sharko knows hold no
  secrets are shown as they are; any other path is hidden like a values file.
- **Two connection checks on the same cluster at the same time no longer make
  one fail.** Stage 1: when the namespace create says AlreadyExists (another
  check made it between our get and our create), the check goes on and never
  deletes that namespace.
- **Demo mode can make changes again, and for real v4 repos, reading an addon's
  values and the missing-resource-limits alerts now read the v4 files.** The
  demo repo held the v4 files and the old v3 files side by side. Sharko refuses
  to write to a repo with both layouts (ErrMixedRepoLayout), so every demo
  write failed with "repo has both layouts", including "Add to catalog" and
  "Add addon" on a cluster page. The check is right; the demo was wrong. Every
  v3 file was removed from the demo seed, for the default demo and the
  generated (bigger) one. The demo now holds what a real v4 user has. Also two
  reads only looked at the v3 files, so they were broken on every real v4 repo
  too, not just the demo: GetAddonValues (an addon's global values) failed with
  "file not found", and the "missing resource limits" alerts never showed on a
  v4 repo. They now read the v4 files (catalog.yaml and values/global/
  respectively).
- **Docs:** new page showing one change made three ways (UI, CLI, API); new
  page on what access Sharko and ArgoCD need on each cluster; how to install
  ArgoCD; GIFs of the two main flows; the whole docs rewritten in plain English
  (PR #9); project contact is now sharko.maintainer@gmail.com and security
  reports go through GitHub private vulnerability reporting.

### Upgrade note

The new ConfigMap `sharko-addon-secret-namespaces` is created in Sharko's
namespace. The chart's RBAC already allows get, list, create, update and delete
on ConfigMaps.

## v4.0.5 — Published from a new, clean copy of the repository, with Go security fixes

**Status:** a patch in the v4 code line. Which versions have been
released, which one is the latest, and what each one published are all listed on
[the releases page](https://github.com/MoranWeissman/sharko/releases) — read it
there rather than here, because a sentence on this page can only describe the day
somebody wrote it.

**Sharko v4 is a technical preview. Do not use Sharko in production.**
See the [v3.0.0 entry](#v300-first-public-release) below.

### What changed

- **No change in how Sharko works.** Sharko's own code is the same as in
  v4.0.4. There are no new features and no bug fixes in the server, the CLI,
  the UI or the Helm chart.
- **Sharko is now built with Go 1.26.9 and a newer `golang.org/x/net`
  (v0.60.0), to pick up their security fixes.** Before, it was built with Go
  1.26.6 and `golang.org/x/net` v0.58.0.
- **The repository was started again from a new, clean copy.** The old Git
  history is not carried over. The release notes on this page still describe
  every earlier version, but the commits and tags behind those versions are
  not in the new repository.
- **Small cleanups in planning notes and docs.** A few old internal names
  and local file paths were removed from planning notes and design docs.
- **The docs site now points search engines at the right address, and every
  page has an "Edit on GitHub" link.**

## v4.0.4 — UI fixes found while recording the demo

**Status:** a bug fix in the v4 code line. Which versions have been
released, which one is the latest, and what each one published are all listed on
[the releases page](https://github.com/MoranWeissman/sharko/releases) — read it
there rather than here, because a sentence on this page can only describe the day
somebody wrote it.

**Sharko v4 is a technical preview. Do not use Sharko in production.**
See the [v3.0.0 entry](#v300-first-public-release) below.

### Bug fixes

- **Switching addons on or off for a cluster said "Changes applied
  successfully" even though only a pull request had been opened.** The page
  now shows the pull request, or says plainly that nothing changed, or shows
  the error if Sharko could not open the pull request.
- **The UI said "GitHub" when the repo was on Gitea or another Git host.**
  Pull request links, the "view all" links and the personal token section now
  name the Git host you actually connected, or use neutral words when Sharko
  does not know it.
- **The addon catalog could say "Not deployed yet" on a card while the
  summary above it counted the same addon as enabled on clusters.** The card
  now uses the same meaning of "Not deployed yet" as the summary. An addon
  that is switched on but not running yet now says so, instead of "Not
  deployed yet".
- **The "Remove from catalog" button used the old repo format's path, so it
  failed on a repo in the new format.** It now uses the new-format path. If
  the addon is still switched on for a cluster, the message names that
  cluster and says to switch it off there first.
- **The playground set up metrics-server without the setting a local kind
  cluster needs, so it never became healthy.** The playground now passes
  `--kubelet-insecure-tls` to metrics-server.
- **`sharko remove-addon` used the old repo format's path, so it failed on a
  repo in the new format.** It now uses the new-format path, opens a pull
  request, and says which clusters still have the addon switched on.
- **The "Edit in GitHub" link on the values editor pointed at the old repo
  format's file.** It now points at the right file for the repo's format, and
  the link only shows when Sharko can build a correct one.
- **The personal token "Test" button only worked on GitHub.** On Gitea and
  Azure DevOps it now checks that the token can read the GitOps repo. On any
  other Git host it says the token was not checked.
- **Un-adopting a cluster said "Cluster un-adopted successfully." even when
  Sharko could not write the change to Git.** The page now shows the failure.
  Removing a cluster, switching addons on or off, and saving a cluster's
  secret path had the same problem and are fixed the same way.

### Documentation

- **The addons guide said removing an addon from the catalog uninstalls it
  everywhere.** It now explains that you switch it off on each cluster first,
  and that the addon's namespace, and some CRDs (for example cert-manager's),
  can stay on the cluster after the addon is switched off.
- **The addons guide showed the old repo layout for values files.** It now
  shows the new layout (`values/global/`, `values/clusters/`,
  `cluster-addons/`) and says where the old layout keeps them.

---

## v4.0.3 — Helm installs can cache the Sigstore trust root

**Status:** a bug fix in the v4 code line. Which versions have been
released, which one is the latest, and what each one published are all listed on
[the releases page](https://github.com/MoranWeissman/sharko/releases) — read it
there rather than here, because a sentence on this page can only describe the day
somebody wrote it.

**Sharko v4 is a technical preview. Do not use Sharko in production.**
See the [v3.0.0 entry](#v300-first-public-release) below.

### Bug fixes

- **Helm installs from v1.23 through v4.0.2 showed every catalogue entry as
  unverified because the trust root could not be cached on a read-only root
  filesystem.** The Sharko chart sets `readOnlyRootFilesystem: true` in the
  security context, but only mounted `/app/data` as writable. The TUF cache
  default path `/tmp/sigstore-tuf` could not be created, which caused the
  startup log to show `mkdir /tmp/sigstore-tuf: read-only file system`, followed
  by 45 lines of `catalog entry signature verification errored`, and 0 verified
  signatures. `docker run` was not affected — only Helm installs with the chart's
  default security context. The fix mounts a writable `/tmp` emptyDir on the
  Sharko container. Operators running v4.0.2 or v4.0.1 can work around the issue
  with the following `extraEnv` override (v3.0.0 and earlier are retired and
  unsupported — upgrade instead):

  ```yaml
  # For v4.0.2 Helm installs (only TUF cache setting needed):
  extraEnv:
    - name: SHARKO_SIGSTORE_TUF_CACHE
      value: "/app/data/sigstore-tuf"

  # For v4.0.1 Helm installs (BOTH settings needed):
  extraEnv:
    - name: SHARKO_SIGSTORE_TUF_CACHE
      value: "/app/data/sigstore-tuf"
    - name: SHARKO_CATALOG_TRUSTED_WORKFLOW_REF
      value: "^refs/heads/main$"
  ```

---

## v4.0.2 — a security patch: x/crypto, gRPC and a refreshed Alpine base

**Status:** a security patch in the v4 code line. Which versions have been
released, which one is the latest, and what each one published are all listed on
[the releases page](https://github.com/MoranWeissman/sharko/releases) — read it
there rather than here, because a sentence on this page can only describe the day
somebody wrote it. Install only published `v4.0.1`-or-later artifacts. This entry
is here so the security work below is on the record; it says nothing about what
is available to download.

**Sharko v4 is a technical preview. Install only published `v4.0.1`-or-later
artifacts. `v3.0.0` and earlier remain retired and unsupported. Do not use Sharko
in production.** See the [v3.0.0 entry](#v300-first-public-release) below.

### Security

- **`golang.org/x/crypto` moves from v0.55.0 to v0.56.0.** That takes the
  upstream fix for `CVE-2026-78662` (`GO-2026-6354`) and `CVE-2026-56855`
  (`GO-2026-6355`), two denial-of-service defects in SSH channel handling in
  `golang.org/x/crypto/ssh`. Sharko does pull that package into the build, through
  `internal/gitprovider` and the Gitea SDK. Whether anything in `v4.0.1` can
  actually reach the affected code is **unresolved**: no call path to the affected
  functions was found, and none was ruled out either. So this is not a fix for a
  defect shown to be exploitable, and it is not a change made after showing the
  old version was harmless — the upstream fix is available, so it is taken.
  v0.56.0 and not v0.57.0 on purpose: across every advisory published for that
  module, the highest version that first carries a fix is 0.56.0, so v0.57.0
  would clear nothing more while raising four other modules for no security gain.
- **`golang.org/x/crypto/openpgp` still has no fix, and is still reported.**
  `GO-2026-5932` says those packages are unmaintained. It names no fixed version
  in any release of `x/crypto`, so no bump clears it. The `openpgp` packages are
  not in Sharko's shipping package graph. It is listed here rather than dropped
  quietly, because a scan of these artifacts will keep showing it.
- **A container image built locally from this work carried 26 fewer Alpine OS
  findings than the published `v4.0.1` image.** That number comes from one
  measurement and nowhere else: a local `docker buildx --load --pull` build at
  commit `871dba44`, with `version.txt` still reading `4.0.1`, scanned on the
  machine that built it. In that image `libcrypto3` and `libssl3` came out at
  `3.3.7-r1` rather than `3.3.7-r0`, which covers `CVE-2026-45447` (High) among
  the 26. The `Dockerfile` did not change for that build: at the time of that
  build `alpine:3.21` resolved to 3.21.8, and that base layer already carries `r1`. `alpine:3.21` is a
  floating tag, so which patch release it resolves to on any later day has to be
  read off the build rather than assumed from this page. The published `v4.0.1`
  image and that local build were scanned with the same tool and the same
  vulnerability database version, so those 26 findings went away because the
  packages moved, not because the scanner's data moved. Being a local build, it
  is not evidence about any image the release pipeline produces: the pipeline
  builds its own image from its own inputs, and what that image contains can only
  be read off that image.
- **The image now requires `libcrypto3` and `libssl3` at `3.3.7-r2` or later.**
  That version covers `CVE-2026-75804` and `CVE-2026-84782` (High). The
  `Dockerfile` asks Alpine 3.21's own repositories for that version, and the image
  build fails rather than install anything older.
- **Four OS findings remain and no version fixes them.** `CVE-2026-85091` in
  `zlib` (High), and `CVE-2025-60876` in `busybox`, `busybox-binsh` and
  `ssl_client` (Medium). Alpine publishes no fixed package for any of them, so
  neither a rebuild nor a base bump clears them. They stay open, and they are
  named here rather than left out.
- **gRPC is at v1.83.2, which covers `CVE-2026-84304`, `CVE-2026-84445` and
  `CVE-2026-84303`.** That landed on `main` after `v4.0.1` was published, not in
  this round. For the published `v4.0.1` artifacts the assessment's finding is:
  **no reachable vulnerable path identified in the assessed `v4.0.1`
  artifacts** — which is a statement about what was looked for and not found,
  not a claim that those artifacts were proven unaffected.
- **`prometheus/prometheus` moves from v0.300.1 to v0.313.3, which clears four
  advisories in the dependency graph only.** That library is a test-only import
  and has never been part of any shipped Sharko binary, so this is not a fix for
  a vulnerability that shipped to anybody.

### Bug fixes

- **`v4.0.1` refuses the signatures on its own catalogue, and the cause is its
  default trust policy rather than anything wrong with the signatures.** A
  `v4.0.1` install shows all 45 embedded catalogue entries as unverified and the
  Marketplace **Verified** badge never lights up. The two settings it ships with
  cannot both be satisfied by any certificate at all: the trusted-identity
  pattern requires a signer whose workflow ref is `refs/heads/main`, while the
  `workflow_ref` claim check requires `refs/tags/v…`. Sharko's release workflow
  is triggered by `workflow_run`, and for that trigger the certificate records
  the ref the workflow file itself sits on, which is always `refs/heads/main` —
  so the second check can never pass.

    **This is not evidence of tampering, and it is worth being plain about
    that**, because "signature refused" is exactly what tampering would also
    look like. Every published `v4.0.1` bundle was re-checked and all 45 are
    genuine: the signature matches, the payload digest matches, the Fulcio
    certificate chain validates, the Rekor transparency-log entry is present and
    valid, and the signing identity is Sharko's own release workflow. Only the
    ref check refused them, and it refused all 45 identically.

    The fix replaces that check, for Sharko's own catalogue only, with a
    stricter one: the certificate must name the exact commit the running binary
    was built from. That accepts the catalogue signed for this release and
    refuses a signature made from any other commit, including a perfectly valid
    signature made later on `main`. Catalogues fetched from
    `SHARKO_CATALOG_URLS` or from `configuration/marketplace-sources.yaml` are
    unaffected — their publishers sign from their own repositories at their own
    commits, and the rule applied to them has not changed. See
    [Catalog trust policy](operator/catalog-trust-policy.md).

    **A `v4.0.1` binary already on disk keeps its own copy of the old policy and
    keeps refusing.** Nothing about changing the source reaches a binary that has
    already been downloaded — the policy is compiled into it. An operator running
    `v4.0.1` has two choices: move to a version that carries the fix, or set
    `SHARKO_CATALOG_TRUSTED_WORKFLOW_REF=^refs/heads/main$`, which is the
    documented override and is what makes the shipped `v4.0.1` accept its own
    catalogue. Which versions carry the fix is answered by
    [the releases page](https://github.com/MoranWeissman/sharko/releases). On Helm
    installs of v4.0.1 and v4.0.2, a second bug (TUF cache on read-only root, fixed
    in v4.0.3) also prevented signature verification — see the
    [v4.0.3 entry](#v403-helm-installs-can-cache-the-sigstore-trust-root) for the
    combined workaround.

### Dependency updates that are not security fixes

Named here because they are easy to read as security work, and they are not: no
advisory applies to any of them.

- `google.golang.org/protobuf` v1.36.11 → v1.36.12, carried along by the gRPC bump.
- `prometheus/client_model` v0.6.2 → v0.6.3.
- `prometheus/common` v0.67.5 → v0.69.0.

### What's new

- **The release workflow builds an SBOM for each container image architecture,
  attests it to that architecture's digest with cosign, and uploads it to the
  release page.** Those steps were added to `.github/workflows/release.yml` on
  2026-09-24. Before them the release published SBOMs for the CLI archives only,
  and a CLI archive SBOM lists Go modules and no Alpine packages at all — which
  is why the 26 OS findings in the published `v4.0.1` image were invisible to
  every dependency review. **No release published before 2026-09-24 carries an
  image SBOM, `v4.0.1` included.** Whether a particular release carries one is
  answered by [the releases page](https://github.com/MoranWeissman/sharko/releases)
  and by the registry, not by this page. The verify command is in
  [Supply chain](operator/supply-chain.md).

---

## v4.0.1 — a chart version pinned without the leading "v" still resolves

**Status:** the version of the v4 technical-preview line that carries the fix
below. It also carries everything in the v4.0.0 entry.

**Sharko v4 is a technical preview. Install only published `v4.0.1`-or-later
artifacts. `v3.0.0` and earlier remain retired and unsupported. Do not use Sharko
in production.** See the [v3.0.0 entry](#v300-first-public-release) below.

### Bug fixes

- **An addon pinned to a chart version without the leading `v` now finds its
  chart.** Helm repositories disagree about that leading `v`: the jetstack index
  publishes cert-manager as `v1.16.3` and carries no bare `1.16.x` entry at all.
  Sharko compared the pinned version against the index entry as an exact string,
  so an addon pinned to `1.16.3` came back as `version 1.16.3 not found for chart
  cert-manager` and every request that has to read the chart's own values failed
  with a 500 — the values editor, the merge preview, the AI annotation of values,
  and adding an addon from a pasted chart URL. Sharko now tries the pinned
  version exactly first and, only if that finds nothing, tries the same version
  with one leading lowercase `v` added or removed. Nothing else changed: a pinned
  pre-release or build suffix is never dropped, so `1.2.3-rc.1` still never
  becomes `1.2.3`; `V1.2.3` still does not match `v1.2.3`; and Sharko still never
  picks a nearby version on its own.
  ([#863](https://github.com/MoranWeissman/sharko/pull/863))

---

## v4.0.0 — tagged, never published

**Status:** the `v4.0.0` tag was created on 2026-08-27 and pushed, and it stays
exactly where it is. Its release run then failed at the release-evidence gate, so
none of the publishing steps ran: there is no `v4.0.0` release page and no
`v4.0.0` artifact of any kind, and none will be produced later — the tag is left
in place rather than moved onto a different commit. This entry lists everything
merged to `main` since v3.0.0 (released 2026-07-21), all of which is in the v4
code line. Install only published `v4.0.1`-or-later artifacts.

**Sharko v4 is a technical preview. Install only published `v4.0.1`-or-later
artifacts. `v3.0.0` and earlier remain retired and unsupported. Do not use Sharko
in production.** See the [v3.0.0 entry](#v300-first-public-release) below.

### Breaking changes

- **A brand-new Sharko no longer starts wide open.** If nobody has created a user
  yet, Sharko now generates a real admin account and password the first time it
  starts, instead of letting anyone in with any login. Anonymous login has been
  removed completely. Get the generated password from the Kubernetes Secret
  `sharko-initial-admin-secret` (or from `~/.sharko/initial-admin.json` if you're
  running Sharko locally, not in a cluster).
  ([#777](https://github.com/MoranWeissman/sharko/pull/777))
- **The important one: Sharko now verifies ArgoCD's own TLS certificate by
  default.** It never did before — the setting existed as a Helm value, an
  environment variable, and a connection field, but every call site ignored
  it, so ArgoCD's bearer token was exposed to anyone who could intercept the
  connection. If your ArgoCD uses a self-signed or internal-CA certificate
  over https, Sharko will now refuse to connect until you either add that CA
  to the Sharko pod's trust store, or explicitly tick "Skip TLS certificate
  verification" in Settings, or set `connection.argocd.insecure=true`.
  Connections saved through the old setup wizard or Settings page already
  had "skip verification" written into them, so most existing installs keep
  working as before — but you should go and untick that box on purpose now
  that it's an honest choice instead of the only option.
  ([#800](https://github.com/MoranWeissman/sharko/pull/800))
- **Taking over a cluster with no ownership markers now stops and makes you
  confirm.** Before, Sharko would let this through quietly. Now you have to read
  a warning about who might own the connection's Secret and confirm you want to
  proceed, every time.
  ([#788](https://github.com/MoranWeissman/sharko/pull/788),
  [#789](https://github.com/MoranWeissman/sharko/pull/789),
  [#790](https://github.com/MoranWeissman/sharko/pull/790))
- **If another tool's ownership marker is still on the cluster's connection
  Secret, takeover now refuses outright — there's no tick-a-box way past it
  anymore.** You have to turn the other tool off and remove its label by hand,
  then run the takeover check again before Sharko will let you continue.
  ([#788](https://github.com/MoranWeissman/sharko/pull/788),
  [#789](https://github.com/MoranWeissman/sharko/pull/789),
  [#790](https://github.com/MoranWeissman/sharko/pull/790))
- **AWS Secrets Manager and Kubernetes addon-secret paths now have a real
  boundary.** An AWS Secrets Manager connection must have a prefix configured,
  and every addon-secret path must sit under it — an empty prefix used to mean
  "the whole AWS account" and is now a configuration error instead. A
  Kubernetes addon-secret path can no longer name a namespace other than the
  one its connection is configured for. If you were relying on either of the
  old, looser behaviors, this breaks on upgrade.
  ([#791](https://github.com/MoranWeissman/sharko/pull/791))
- **A cluster whose connection skips certificate checks no longer receives
  addon secrets.** If a cluster's kubeconfig or ArgoCD connection has TLS
  verification turned off (`insecure-skip-tls-verify` / `insecure: true`),
  Sharko now refuses to deliver any secret to it — reads, deletes, and
  connectivity checks still work, only secret delivery stops. Fix the
  cluster's connection with real CA data to get delivery working again; a
  test estate that intentionally uses self-signed clusters can build the
  binary with the `sharko_unverified_dest_ok` tag instead.
  ([#792](https://github.com/MoranWeissman/sharko/pull/792))
- **Same rule now also covers a cluster registered with a plain `http://`
  address, not just one that skips certificate checks.** Plain http is
  worse than skip-verify — anyone on the network path can read the value
  with no attack needed at all — so it gets the same refusal.
  ([#799](https://github.com/MoranWeissman/sharko/pull/799))
- **Sharko no longer accepts a secret definition over the API.**
  `POST /api/v1/addon-secrets` and `DELETE /api/v1/addon-secrets/{addon}` are
  gone — every addon-secret refresh now reads its definition from the Git
  catalog only, the same source the scheduled sync already used. If anything
  in your setup called those two endpoints directly, define the secret in the
  catalog in Git instead.
  ([#794](https://github.com/MoranWeissman/sharko/pull/794))
- **The Helm chart no longer grants itself a cluster-wide read of every
  Secret on the host cluster.** Permissions are now scoped per namespace —
  ArgoCD's own namespace, plus the namespace of each configured Kubernetes
  secrets-backend connection — instead of one blanket cluster-wide rule. If
  you use the Kubernetes secrets backend in a namespace other than Sharko's
  own release namespace, list that namespace in the new chart setting
  `rbac.k8sSecretsProviderNamespaces`, or Sharko won't be able to read
  secrets there after upgrading.
  ([#793](https://github.com/MoranWeissman/sharko/pull/793))

### What's new

#### A new repo format for clusters and addons (v4)

Sharko can now run entirely off a flat, self-describing set of files in your
Git repo instead of the older nested layout: a root `managed-clusters.yaml`,
a root `catalog.yaml` (the approved-addons list), a root engine file, and one
`cluster-addons/<cluster-name>.yaml` per cluster. A small Helm chart (the
"engine") turns those files straight into ArgoCD ApplicationSets — no
generated/baked catalog step in between.
([#619](https://github.com/MoranWeissman/sharko/pull/619),
[#648](https://github.com/MoranWeissman/sharko/pull/648),
[#649](https://github.com/MoranWeissman/sharko/pull/649),
[#650](https://github.com/MoranWeissman/sharko/pull/650),
[#666](https://github.com/MoranWeissman/sharko/pull/666))

- Every everyday operation now works end to end on the new format: editing or
  deleting a catalog entry, adopting or unadopting a cluster, changing which
  addons are on for a cluster, and removing a cluster altogether all go
  through the same preview-then-pull-request flow.
  ([#774](https://github.com/MoranWeissman/sharko/pull/774),
  [#775](https://github.com/MoranWeissman/sharko/pull/775),
  [#779](https://github.com/MoranWeissman/sharko/pull/779))
- **A one-pull-request migration** converts an existing repo from the old
  layout to the new one in a single commit; nothing stops working while you
  decide when to run it, and the old layout keeps being read right up until
  you do.
  ([#636](https://github.com/MoranWeissman/sharko/pull/636))
- **The engine chart is signed and published as an OCI chart** on every
  Sharko release, and picks up version-pin upgrade pull requests on its own.
  ([#623](https://github.com/MoranWeissman/sharko/pull/623))
- **The CLI has full parity with the new format**, including `takeover`,
  `takeover-preflight`, `drop-legacy-labels`, `unregister-consequences`,
  `enable-addon`, `disable-addon`, and `upgrade-clusters` — and every dry-run
  in the CLI now prints the real file-by-file diff instead of a placeholder.
  ([#776](https://github.com/MoranWeissman/sharko/pull/776))
- **Every preview in the UI shows the real file content, not a placeholder** —
  adding an addon, editing the catalog, adopting or removing a cluster,
  editing values.
  ([#780](https://github.com/MoranWeissman/sharko/pull/780))

#### Taking over a cluster someone else set up

Sharko can now take over a cluster that was registered outside of it — a
safety preflight check first, then an in-place swap of the ArgoCD connection
Secret, dropping any legacy labels, and a clear list of what breaks if you
walk away instead of finishing the takeover.
([#643](https://github.com/MoranWeissman/sharko/pull/643)). This flow was
hardened further this arc — see Breaking changes above for what that means
for you.

#### Secret Sync (was "Managed Secrets")

A page that shows every secret Sharko manages on your clusters — both
connection secrets and the values secrets it writes for addons — with
refresh, sync, and diff actions, worst-first ordering, and a 30-second
self-refresh. Renamed from "Managed Secrets" partway through, with a real off
switch for the values engine and a docs page naming the boundary promise.
([#713](https://github.com/MoranWeissman/sharko/pull/713),
[#715](https://github.com/MoranWeissman/sharko/pull/715),
[#727](https://github.com/MoranWeissman/sharko/pull/727))

- **Sharko won't touch a secret it didn't create.** If it finds one with its
  label but no record of writing it, that secret is marked "Foreign" and left
  alone. ([#719](https://github.com/MoranWeissman/sharko/pull/719))
- **Leftover secrets are found, not just ignored.** If a catalog entry that
  used to push a secret gets deleted, the secret it left behind is now
  detected and shown as "Orphaned," with an operator-gated delete that names
  exactly what it's about to remove.
  ([#753](https://github.com/MoranWeissman/sharko/pull/753),
  [#754](https://github.com/MoranWeissman/sharko/pull/754))

#### Native Gitea support

Gitea is now a first-class Git provider option alongside GitHub and Azure
DevOps, with both read and write support (branches, files, pull requests,
merges).
([#607](https://github.com/MoranWeissman/sharko/pull/607),
[#608](https://github.com/MoranWeissman/sharko/pull/608))

#### Dashboard rebuilt

The dashboard was redesigned twice this arc and landed as a work queue: pull
requests and problems lead, and the old scattered stat cards collapse into
one clickable fleet strip.
([#670](https://github.com/MoranWeissman/sharko/pull/670),
[#674](https://github.com/MoranWeissman/sharko/pull/674)) A long series of
hands-on test walks then polished wording and behavior across almost every
screen — clusters, addons, observability, marketplace — too many individual
fixes to list here one by one.

#### Faster pages

The server stopped rebuilding its ArgoCD and Git clients on every single
request, and the UI now shows last-known data immediately and refreshes in
the background instead of blanking the screen while it waits.
([#673](https://github.com/MoranWeissman/sharko/pull/673)) Two slow
per-request lookup patterns were fixed and hot reads now answer from a short
cache. ([#692](https://github.com/MoranWeissman/sharko/pull/692))

#### Clearer errors

Every error the server returns now has the same shape — a plain headline,
the cause, a hint, and a machine-readable code — and the UI renders that
structure instead of gluing message fragments together.
([#694](https://github.com/MoranWeissman/sharko/pull/694)) If ArgoCD becomes
unreachable or rejects Sharko's token, you now get an honest "can't check
right now" state instead of being bounced back to first-time setup.
([#693](https://github.com/MoranWeissman/sharko/pull/693))

#### Release process, now backed by evidence

- **A tag can only publish once every real check has passed** — the full
  end-to-end suite, the docs build, lint, and the performance check — not
  just the everyday quick CI run.
  ([#781](https://github.com/MoranWeissman/sharko/pull/781))
- **arm64 images are now genuinely cross-compiled** instead of built under
  slow emulation (which had been silently failing), and every CLI release
  ships a real SBOM.
  ([#758](https://github.com/MoranWeissman/sharko/pull/758))
- **A new end-to-end suite runs against a real Gitea server in CI**, not just
  a stand-in, catching drift between the two.
  ([#757](https://github.com/MoranWeissman/sharko/pull/757))

#### Open source readiness

- Dependency and vulnerability scanning are now wired into CI; the first run
  caught and fixed several real advisories.
  ([#728](https://github.com/MoranWeissman/sharko/pull/728))
- The AI tooling used to help build Sharko (BMAD workflow skills, team role
  files) is now in the public repo with proper MIT attribution, plus a guide
  for anyone who wants to use the same setup.
  ([#745](https://github.com/MoranWeissman/sharko/pull/745))
- Version numbers, the changelog, and documentation links were swept to say
  the true, current thing.
  ([#729](https://github.com/MoranWeissman/sharko/pull/729))

#### Smaller things

- API tokens get a lifecycle: they expire (90 days by default) and can be
  renewed or revoked, and sessions now enforce their own expiry too.
  ([#632](https://github.com/MoranWeissman/sharko/pull/632))
- API tokens now survive a restart — they used to be wiped out every time the
  Sharko pod restarted; they're now saved (as a hash, never the raw value) so
  they keep working across restarts.
  ([#783](https://github.com/MoranWeissman/sharko/pull/783))
- A stuck fight over cluster labels now raises a real Kubernetes event
  (`DriftDetected`), visible with `kubectl get events`, instead of only
  showing up in an internal log line.
  ([#770](https://github.com/MoranWeissman/sharko/pull/770))

### Removed

- **Sharko explored a Kubernetes operator** (a CRD and controller for driving
  addon labels directly from a custom resource) and decided not to ship it —
  the direction settled on the engine chart instead. The code is kept on the
  `operator-shelf` branch, not deleted, but it is not part of the product.
  ([#619](https://github.com/MoranWeissman/sharko/pull/619))
- **The catalog-scanning bot is parked for good.** By default it only scans
  and reports now, even when triggered manually — it will not open a pull
  request unless you explicitly ask it to.
  ([#782](https://github.com/MoranWeissman/sharko/pull/782))

### Security

- **The addon-values engine refuses to update or delete a secret it did not
  create.** ([#719](https://github.com/MoranWeissman/sharko/pull/719))
- Dependency and vulnerability scanning caught and fixed three real,
  reachable advisories (gRPC, `x/text`, and sigstore-go).
  ([#728](https://github.com/MoranWeissman/sharko/pull/728))
- **Secret values never reach the logs.** Five lines that logged the length
  of a fetched value no longer do — including two that logged the length of
  a whole kubeconfig at the normal log level, not just the debug level. A
  new test drives a known fake value through every delivery path and
  confirms it never turns up in a log line, a metric, an audit entry, or an
  error message.
  ([#798](https://github.com/MoranWeissman/sharko/pull/798))
- **The shipped container image now runs on Go 1.25.12,** clearing eleven
  known high-severity CVEs in the Go standard library's certificate, TLS,
  HTTP/2, and DNS handling that were baked into the previous image. If
  you're running an older image, update it.
  ([#795](https://github.com/MoranWeissman/sharko/pull/795))
- See "The important one: Sharko now verifies ArgoCD's own TLS certificate
  by default," "AWS Secrets Manager and Kubernetes addon-secret paths now
  have a real boundary," "A cluster whose connection skips certificate
  checks no longer receives addon secrets" (and the plain-`http://` case
  right after it), and "The Helm chart no longer grants itself a
  cluster-wide read of every Secret" under Breaking changes above.

### Bug fixes

- **A secret that appeared on a cluster between Sharko's ownership check and
  its write is now correctly reported as somebody else's, not as a generic
  failure.** This closes a race in the ownership gate: Sharko never actually
  overwrote another tool's secret either way, but before this fix the
  refusal could show up as a plain error instead of the real "this belongs
  to something else" message.
  ([#797](https://github.com/MoranWeissman/sharko/pull/797))
- **A Secret Sync row that was refused now shows the real reason** instead
  of the generic "the last check didn't finish" — this covers rows refused
  by the new TLS-verification and secret-path-boundary checks above.
  ([#801](https://github.com/MoranWeissman/sharko/pull/801))

### Internal

- Consolidated ArgoCD cluster Secret writer to a single reconciler (`internal/clusterreconciler`). The legacy 3-minute `argosecrets.Reconciler` loop was retired. The `argosecrets.Manager` (pure CRUD writer for direct kubeconfig writes) remains. No user action needed; convergence behavior is unchanged. (Operator Phase 0: PR #588)
- The UI's code now runs through a linter in CI, so obvious front-end mistakes get caught before merge instead of after.
  ([#772](https://github.com/MoranWeissman/sharko/pull/772))
- Real security checks (Go static analysis, a container image scan, a UI
  dependency audit) now run on every pull request, not just at some other
  time.
  ([#795](https://github.com/MoranWeissman/sharko/pull/795))
- The CI job that only ever searched for forbidden text was renamed from
  "Security Scan" to "Forbidden Content Check," so its name matches what it
  actually does. If your fork's branch protection rules or your own
  automation reference the old job name, update them.
  ([#795](https://github.com/MoranWeissman/sharko/pull/795))

---

## v3.0.0 — First public release

!!! danger "v3.0.0 is retired and unsupported"
    `v3.0.0` and every earlier tag are unsafe, retired, and unsupported.
    Install only published `v4.0.1`-or-later artifacts. What went wrong and
    what to do:
    [SECURITY.md](https://github.com/MoranWeissman/sharko/blob/main/SECURITY.md#why-v300-is-retired).

**Status:** released 2026-07-21 — retired, unsafe, unsupported.

v3.0.0 is Sharko's **first public release** — the addon-management server for
Kubernetes clusters, built on ArgoCD. Sharko is a guest on your ArgoCD: Git stays
the source of truth, ArgoCD deploys the workloads, and Sharko owns the
assignment-and-secrets layer between Git and your clusters, with a UI/API/CLI, an
addon catalog, preview-before-change, and an in-memory activity history on top.

### Breaking changes

None applicable — this is the first public release. Prior v2.x tags were
pre-public development milestones.

### What's new

- **GitOps agent** — drift detection + OutOfSync for Sharko-managed clusters, a
  read-only live label diff, and opt-in self-heal (default off).
- **Git-native config** — server settings and connection/AI non-secret fields are
  declarable from Git (Helm → env → git-wins), while encrypted secrets are always
  preserved and never written to Git.
- **Kubernetes events** — Sharko emits Warning/Normal events for AWS/ArgoCD/cluster/
  PR/reconciler activity so failures surface in `kubectl get events`.
- **Addons Marketplace** — searchable catalog with git-native sources and verified
  discovery.
- **"Cluster secret sync"** — the cluster-detail area that keeps each cluster's
  ArgoCD Secret matching Git (addon labels drive ArgoCD's ApplicationSet), renamed
  from the vaguer "GitOps Sync" with an honest explanation.
- **"Why Sharko" guide** — a new docs page explaining the two GitOps loops,
  guest-not-owner positioning, and how Sharko relates to ArgoCD.
- **"Sharko's home cluster" card** — the dashboard now shows where Sharko & ArgoCD
  run (Kubernetes version, node count, health).
- Dozens of first-impression UI fixes across the dashboard, clusters page, and
  addon catalog (the local-walk polish bundle).

### Security

- Secret values are never written to Git — only references/paths.
- Cluster connection credentials are encrypted at rest; the git-native config merge
  preserves encrypted material and emits zero secret env vars.

### Known limitations (honest)

- Status is visible via Sharko's UI/API + Kubernetes events today; a kubectl-native
  desired-state object (an operator) is on the roadmap, not in this release.
- ESO integration is optional and on the near-term roadmap; Sharko manages secrets
  directly today.

---

## v2.3.0 — UX overhaul + cross-account EKS identity

**Status:** released 2026-07-06

v2.3.0 is a UX-focused release that unifies how Sharko talks about status
across the whole UI, fixes the misleading first-run experience, and closes
a real bug where cross-account EKS clusters could mint tokens with the
wrong identity. No breaking changes.

### Breaking changes

No breaking changes — v2.3.0 is a minor release.

### What's new

- **One status vocabulary everywhere.** "Catalog Only" is now two honest
  states — "Not deployed yet" (fine) vs. "Missing from ArgoCD" (a real
  problem) — and every cluster gets a single composite status pill with an
  accessible breakdown instead of up to four separate hover-only pills.
  The confusing purple color is gone; a consistent color law (green =
  working, blue = in progress, amber = needs attention, red = problem, gray
  = inactive) now applies product-wide.
  (V2-cleanup-61.2: PR [#467](https://github.com/MoranWeissman/sharko/pull/467))
- **Honest first run.** A brand-new install no longer shows a green
  "all systems operational" dashboard with nothing connected — it now says
  "Nothing connected yet" and guides you to register a cluster or browse
  the Marketplace. The Marketplace is now the front door for adding
  addons, and a one-time note explains why a change opened a pull request
  instead of applying immediately.
  (V2-cleanup-61.3: PR [#468](https://github.com/MoranWeissman/sharko/pull/468))
- **Clearer navigation.** "Manage" is renamed "Monitor" (it only ever held
  read-only pages) and "Dashboards" is renamed "External Dashboards";
  non-admin users can now reach the Settings page they already had partial
  access to.
  (V2-cleanup-61.3: PR [#468](https://github.com/MoranWeissman/sharko/pull/468))
- **Register-cluster dialog reordered.** You now pick Direct or Discovery
  mode first, then only see the fields that mode needs; Discovery mode
  explains Role ARNs with a worked example. The old, separate Upgrade
  Checker page is gone — its checks now live inside each addon's own
  Upgrade tab, so there's one place to look instead of two.
  (V2-cleanup-61.4: PR [#469](https://github.com/MoranWeissman/sharko/pull/469))
- **Per-cluster Role ARN now works end-to-end.** A Role ARN entered at
  registration is saved and actually used when minting EKS tokens, so a
  cluster found through cross-account discovery authenticates with the
  right identity instead of a default one.
  (V2-cleanup-62.2: PR [#466](https://github.com/MoranWeissman/sharko/pull/466))
- **New EKS live-test harness** (`scripts/eks-live-test.sh`) with a
  companion runbook, for proving the EKS credential path against a real
  cluster end-to-end.
  (V2-cleanup-62.1: PR [#464](https://github.com/MoranWeissman/sharko/pull/464))

### Bug fixes

- **Dark mode, dead links, and stale UI copy fixed** across the app —
  broken deep links into the Clusters page, leftover light-mode-only
  borders, outdated command-palette entries, and addon names that were
  incorrectly capitalized.
  (V2-cleanup-61.1: PR [#465](https://github.com/MoranWeissman/sharko/pull/465))

### Removed

- **Dropped the unused `mkdocs-redirects` plugin.** It started injecting
  an unrelated docs-tool advertisement into every build, and our redirect
  map was empty anyway — removing it fixes the build and drops a
  dependency we never used.
  (PR [#470](https://github.com/MoranWeissman/sharko/pull/470))

## v2.2.1 — Post-release safety fixes

**Status:** released 2026-07-06

v2.2.1 is a patch release that closes five gaps found in a post-release
review of v2.2.0's cluster-connection changes — most importantly, two
ways cluster removal or a bad config file could have deleted an ArgoCD
secret Sharko didn't own. No breaking changes.

### Breaking changes

No breaking changes — v2.2.1 is a patch release.

### Bug fixes

- **Removing a cluster can no longer delete an ArgoCD secret Sharko
  doesn't own.** Removal now checks the secret's own ownership label
  before deleting it, instead of trusting Sharko's local records alone —
  closing a path where a retried removal (after the underlying pull
  request had already merged) could wipe out a connection someone else
  set up.
  (V2-cleanup-60.1: PR [#459](https://github.com/MoranWeissman/sharko/pull/459))
- **An unrecognized config version is now a hard error instead of being
  silently read as "zero clusters."** And if Sharko ever does compute zero
  clusters while ArgoCD secrets clearly still exist, the automatic cleanup
  sweep now holds instead of deleting everything — closing the class of
  bug that could wipe every managed cluster secret at once.
  (V2-cleanup-60.2: PR [#460](https://github.com/MoranWeissman/sharko/pull/460))
- **Fixed a label flip-flop between Sharko's two internal reconcilers** on
  self-managed clusters, where each one kept rewriting the other's legacy
  label spelling back and forth.
  (V2-cleanup-60.3: PR [#461](https://github.com/MoranWeissman/sharko/pull/461))
- **Per-cluster credential routing fixed** — clusters registered with an
  inline kubeconfig now work correctly no matter which secret backend
  (AWS Secrets Manager, Kubernetes Secrets, etc.) is configured for the
  rest of Sharko.
  (V2-cleanup-60.4: PR [#463](https://github.com/MoranWeissman/sharko/pull/463))
- **Cluster registration no longer silently defaults to the EKS-token
  credential path** — you now have to choose it explicitly.
  (V2-cleanup-60.4: PR [#463](https://github.com/MoranWeissman/sharko/pull/463))

### Security

- **Content-policy cleanup** across docs and historical planning files,
  plus assorted CI workflow hardening (matrix-version handling, guard
  against a false-empty check silently passing).
  (V2-cleanup-60.5: PR [#462](https://github.com/MoranWeissman/sharko/pull/462))

## v2.2.0 — sharko.dev identifiers + self-managed connections + System page

**Status:** released 2026-07-05

v2.2.0 moves Sharko's own API group and annotation identifiers to the
maintainer-owned `sharko.dev` domain, adds a first-class "self-managed"
option for ArgoCD connections, and ships the first read-only System page.
No breaking changes for existing installs — old `sharko.io`-prefixed
config is still read automatically.

### Breaking changes

No breaking changes — existing `sharko.io/v1` config and annotations
continue to be read; only newly written config switches to `sharko.dev/v1`.

### What's new

- **Identifiers move to the sharko.dev domain.** Sharko's API group and
  annotation prefixes now read old `sharko.io` names for backward
  compatibility, but emit the new `sharko.dev` names going forward — the
  old domain isn't one the project actually owns.
  (V2-cleanup-59: PR [#457](https://github.com/MoranWeissman/sharko/pull/457),
  V2-cleanup-58: PR [#456](https://github.com/MoranWeissman/sharko/pull/456))
- **"Connection managed by: me"** — a new first-class option for
  ArgoCD connections you set up and manage yourself. Sharko syncs only its
  addon labels onto the connection and never writes or rotates the
  underlying secret.
  (V2-cleanup-57.2: PR [#454](https://github.com/MoranWeissman/sharko/pull/454))
- **New System page (phase 1).** One read-only screen shows the whole
  chain — Sharko, ArgoCD, the Git repo, and clusters — plus the ArgoCD
  version Sharko detected against the range it's tested with.
  (V2-cleanup-57.3: PR [#453](https://github.com/MoranWeissman/sharko/pull/453))
- **Weekly ArgoCD compatibility testing.** A new CI job tests Sharko
  against the three newest ArgoCD minor versions every week and publishes
  the tested range — currently **v3.2–v3.4**.
  (V2-cleanup-57.1: PR [#452](https://github.com/MoranWeissman/sharko/pull/452),
  PR [#455](https://github.com/MoranWeissman/sharko/pull/455))
- **Status now says whose connection it's describing** — ArgoCD's view of
  a cluster vs. Sharko's — and the `/providers` endpoint reports its
  configured secret-name prefix.
  (PR [#450](https://github.com/MoranWeissman/sharko/pull/450),
  PR [#447](https://github.com/MoranWeissman/sharko/pull/447))
- **AI assistant is now opt-in** — hidden by default until enabled.
  (V2-cleanup-55.4: PR [#449](https://github.com/MoranWeissman/sharko/pull/449))

### Bug fixes

- **Certificate-authenticated clusters (kind, kubeadm, on-prem) get the
  right secret shape.** They were previously written as if they were an
  EKS cluster; the secret writer now recognizes client-certificate
  kubeconfigs and gives them a real TLS cluster secret.
  (V2-cleanup-56.1: PR [#451](https://github.com/MoranWeissman/sharko/pull/451))

## v2.1.0 — Secret-backend fix + credential-source clarity

**Status:** released 2026-07-04

v2.1.0 is a feature release that restores cluster registration through the
configured secret backend, adds an explicit choice for how each cluster's
credentials are supplied, and cleans up a large amount of unreachable UI.
No breaking changes.

### Breaking changes

No breaking changes — v2.1.0 is a minor release.

### What's new

- **Cluster registration uses your configured secret backend again.**
  Both AWS Secrets Manager and Kubernetes Secrets work as registration
  targets, and saving a connection now hot-reloads the credential provider
  without a restart.
  (V2-cleanup-53.1: PR [#444](https://github.com/MoranWeissman/sharko/pull/444))
- **Explicit choice for how Sharko gets a cluster's credentials** at
  registration time — paste a kubeconfig inline, point at a secret, or use
  an EKS token — instead of one silent default.
  (creds-reframe-1/2/3: PRs [#433](https://github.com/MoranWeissman/sharko/pull/433),
  [#434](https://github.com/MoranWeissman/sharko/pull/434))
- **UI labels whose connection a status is showing** (ArgoCD → cluster vs.
  Sharko → cluster) and explains each credential-source option in plain
  English.
  (V2-cleanup-55.3: PR [#447](https://github.com/MoranWeissman/sharko/pull/447))
- **Deleted ~1,900 lines of unreachable UI** — old Connections, Docs, and
  Version-Matrix views plus stale styling left over from earlier
  redesigns.
  (PR [#442](https://github.com/MoranWeissman/sharko/pull/442))
- **Pre-publicity documentation honesty pass** — accurate Apache-2.0
  license claim, a "why not just ApplicationSets?" explainer, honest
  CNCF-progress wording, and a new page explaining what happens if you
  remove Sharko.
  (V2-cleanup-54.1: PR [#443](https://github.com/MoranWeissman/sharko/pull/443))

### Bug fixes

- **Shared credential-lookup fix** — Diagnose, adopt, remove, addon
  operations, and the secrets endpoint all resolve a cluster's stored
  secret path correctly now, instead of some of them passing the raw
  cluster name.
  (V2-cleanup-55.1: PR [#448](https://github.com/MoranWeissman/sharko/pull/448))
- **Settings secrets-provider page only shows real backend choices** (no
  more confusing aliases), and its prefix field round-trips correctly on
  save.
  (V2-cleanup-55.2: PR [#446](https://github.com/MoranWeissman/sharko/pull/446))

## v2.0.3 — Bootstrap addon-deployment fix

**Status:** shipped as part of v2.1.0 (2026-07-04) — no standalone v2.0.3
build was ever tagged; the fix below landed under the v2.1.0 release
instead.

v2.0.3 is a patch release that fixes a high-severity bug in the bootstrap
Helm chart: it read the addon catalog at the wrong path, so the chart
generated no ArgoCD ApplicationSets and **no addon ever deployed to any
cluster**. No breaking changes.

### Breaking changes

No breaking changes — v2.0.3 is a patch release.

### Bug fixes

- **Bootstrap chart now actually deploys addons.** The chart that turns the
  addon catalog into ArgoCD ApplicationSets read the addon list from the
  top level (`.Values.applicationsets`), but Sharko writes the catalog under
  the `sharko.io/v1` envelope, so the list lives at
  `.Values.spec.applicationsets`. The mismatch meant the chart rendered zero
  AppProjects and zero ApplicationSets regardless of catalog contents — every
  addon showed "not deployed." The template (and the namespace helper, which
  additionally referenced a non-existent `appName` field instead of `name`)
  now read the catalog at the correct enveloped path. A new render regression
  test renders the bootstrap chart against an enveloped catalog and fails if
  it produces no ApplicationSet, and CI's Helm job now renders the bootstrap
  chart on every PR so this can never silently regress.
  (V2-cleanup-17)

### Upgrading — existing repos need a manual one-time fix

The fix above is in Sharko's source templates, so **newly initialized**
repos get the corrected chart automatically. But repos that were already
initialized by an earlier Sharko version still carry the old, broken
bootstrap chart committed in Git — upgrading Sharko does **not** rewrite
those files. Until you apply the fix below, addons in those repos will keep
showing "not deployed."

Sharko has no "re-bootstrap" or "update the bootstrap chart" command today:
`sharko init` refuses to run on an already-initialized repo, and no
reconciler owns the bootstrap chart files. So apply this 2-line correction
by hand in your config repo (the one Sharko commits to), then commit it:

1. In `bootstrap/templates/addons-appset.yaml`, change both
   `.Values.applicationsets` references to `.Values.spec.applicationsets`.
2. In `bootstrap/templates/_helpers.tpl`, change `$.Values.applicationsets`
   to `$.Values.spec.applicationsets` (and, if your copy of the
   `addon.namespacesCSV` helper references `$a.appName`, change it to
   `$a.name`).

Once committed and synced, ArgoCD will generate the missing ApplicationSets
and your enabled addons will deploy.

> **Backlog:** an automated "refresh the bootstrap chart in an existing
> repo" flow (e.g. a `sharko init --update` / re-bootstrap path, or a
> reconciler that owns the bootstrap chart) is tracked as a follow-up so
> future template fixes reach existing repos without manual edits.

## v2.0.2 — First-run smoke-test fixes

**Status:** released 2026-06-07

v2.0.2 is a patch release that closes the issues the maintainer found
during hands-on first-run testing of v2.0.1 — kubeconfig cluster
registration, cluster removal, the marketplace add-addon flow, the setup
wizard, and dev tooling. No breaking changes.

### Breaking changes

No breaking changes — v2.0.2 is a patch release.

### What's new

- **Setup wizard now probes the Git repo state before offering to
  initialize it** — Step 4 carries honest wording so operators aren't told
  an already-initialized repo is empty.
  (V2-cleanup-9: PR [#392](https://github.com/MoranWeissman/sharko/pull/392))
- **Marketplace "Add addon to catalog" flow reaches parity with the init
  flow** — an auto-merge/manual toggle that actually takes effect, a dry-run
  preview of the catalog files that will be written, step-by-step Git
  progress, a clickable pull-request link, and post-submit navigation (to
  the new addon if it auto-merged, or to the pending-PR list if manual).
  (V2-cleanup-14: PR [#397](https://github.com/MoranWeissman/sharko/pull/397))
- **Curated design-history docs page added; remaining v1.x user-facing
  cruft removed** from the docs.
  (V2-cleanup-7: PR [#388](https://github.com/MoranWeissman/sharko/pull/388))

### Bug fixes

- **Kubeconfig cluster registration now works end-to-end.** Three fixes
  combine: registration writes the ArgoCD cluster Secret directly
  ([#391](https://github.com/MoranWeissman/sharko/pull/391)); that Secret is
  protected from the orphan-sweep reconciler during the registration
  window, and the bootstrap probe lists ArgoCD apps instead of fetching one
  by name ([#394](https://github.com/MoranWeissman/sharko/pull/394)); and the
  reconcilers preserve the bearer token so a kubeconfig cluster's Secret
  keeps its correct shape instead of being rebuilt into a broken AWS
  exec-plugin form ([#395](https://github.com/MoranWeissman/sharko/pull/395)).
  (V2-cleanup-8.2/8.3, 11, 12)
- **Cluster removal now honors the auto-merge choice**, like the init and
  register flows — previously the removal pull request was silently left
  open even when auto-merge was selected.
  (V2-cleanup-13: PR [#396](https://github.com/MoranWeissman/sharko/pull/396))
- **Clearer ArgoCD permission handling in the dev environment** — the dev
  install grants the admin apiKey RBAC, and Sharko gives a clearer message
  when ArgoCD denies its token.
  (V2-cleanup-10: PR [#393](https://github.com/MoranWeissman/sharko/pull/393))

### Maintainer tooling

- **`scripts/sharko-dev.sh` reliability fixes** — corrected preflight
  arithmetic, logging routed to stderr, a next-steps footer, and the
  reconciler enabled in the dev install.
  (V2-cleanup-8.1: PR [#390](https://github.com/MoranWeissman/sharko/pull/390))

## v2.0.1 — Release pipeline fix

**Status:** released 2026-06-04

### Bug fixes

- **Release pipeline** — dropped Windows from GoReleaser so release runs
  cleanly on the GitHub Actions Linux runners. No functional change to
  the Sharko binary; Linux and macOS artifacts are unaffected.

## v2.0.0 — Production launch

**Status:** released 2026-06-03

### Breaking changes

No breaking changes — v2.0.0 is the first production release of Sharko.

### What's new

- **Performance baselines + SLO targets per critical path** — p50 / p95 / p99
  measurements per phase per surface across cluster registration, addon
  cycle, catalog scan, and dashboard read paths; SLO targets + error
  budgets + burn-rate thresholds documented; a workflow_dispatch
  perf-baseline-refresh job and a comparator binary with `-emit` mode
  gate every PR against the committed baselines.
  (V2-1: PRs [#362](https://github.com/MoranWeissman/sharko/pull/362),
  [#363](https://github.com/MoranWeissman/sharko/pull/363),
  [#364](https://github.com/MoranWeissman/sharko/pull/364),
  [#365](https://github.com/MoranWeissman/sharko/pull/365))
- **100% slog logging with correlation IDs and sensitive-field redaction** —
  all internal callers migrated from stdlib `log` to `log/slog`;
  `request_id` propagated across middleware, reconciler, prtracker,
  orchestrator, and API handlers; a slog.Handler wrapper redacts tokens,
  kubeconfigs, and secret bodies before they hit any sink.
  (V2-2: PRs [#367](https://github.com/MoranWeissman/sharko/pull/367),
  [#368](https://github.com/MoranWeissman/sharko/pull/368),
  [#369](https://github.com/MoranWeissman/sharko/pull/369))
- **Prometheus telemetry for SLO surfaces** — histogram + counter
  exposition with V2-1.2-sized buckets, OpenTelemetry-conventional
  metric naming, exemplars carrying `request_id`, a Helm-shipped
  PrometheusRule template with multi-window multi-burn-rate alerting
  rules, and an operator runbook covering every alert.
  (V2-3: PRs [#371](https://github.com/MoranWeissman/sharko/pull/371),
  [#372](https://github.com/MoranWeissman/sharko/pull/372),
  [#373](https://github.com/MoranWeissman/sharko/pull/373))
- **CNCF foundation docs and GitHub config** — `MAINTAINERS`,
  `GOVERNANCE`, `CODE_OF_CONDUCT` (Contributor Covenant 2.1),
  `CONTRIBUTING`, `SECURITY`, and `ADOPTERS` at the repo root; DCO
  `Signed-off-by` enforcement; YAML issue templates (bug / feature /
  docs / security); GitHub Discussions enabled with a Roadmap input
  category.
  (V2-6 subset: PR [#366](https://github.com/MoranWeissman/sharko/pull/366))
- **Operator runbook coverage for the 57 inventoried failure modes** —
  runbook style guide + failure-mode index (57 modes: P0=12, P1=28,
  P2=12) shipped first; 35 new runbooks landed in 3 sequential PRs
  (12 P0 + 11 P1 Providers/Catalog + 14 P1
  API/Orchestrator/Reconciler/Webhook/AI/Adopt); a style-compliance
  refresh closed the gap on 9 existing pages. Every operator-facing
  failure mode in the P0+P1 tiers now has a Symptoms → Diagnosis →
  Mitigation → Root cause → Prevention runbook.
  (V2-4: PRs [#375](https://github.com/MoranWeissman/sharko/pull/375),
  [#376](https://github.com/MoranWeissman/sharko/pull/376),
  [#377](https://github.com/MoranWeissman/sharko/pull/377),
  [#378](https://github.com/MoranWeissman/sharko/pull/378),
  [#379](https://github.com/MoranWeissman/sharko/pull/379))
- **Public roadmap + API stability contract** — a community roadmap
  page captures the v3+ trajectory (fine-grained RBAC, SSO,
  multi-ArgoCD, operator mode, rule-based auto-merge); an API
  stability page tiers all 128 endpoints (95 stable / 26 beta / 7
  alpha) with a deprecation policy (1 MINOR version lead time,
  `// Deprecated:` doc-comment + release-notes entry + WARN log +
  removal in subsequent minor).
  (V2-6.3: PR [#380](https://github.com/MoranWeissman/sharko/pull/380))
- **v2.0.0 threat model + 3rd-party security review bundle** — a
  STRIDE-per-trust-boundary threat model covering 6 primary boundaries
  × 6 STRIDE categories (36 cells), 40 mitigations (~95% citing
  V2-shipped artifacts), and 11 residual-risk gaps; a
  security-review-prep bundle ready for an external consultant
  (CNCF-coordinated or directly contracted). Disclosure SLO formalized:
  5 business days acknowledgment, 30-day HIGH fix, 90-day MEDIUM.
  (V2-6.5: PR [#381](https://github.com/MoranWeissman/sharko/pull/381))

### Removed

*Nothing removed. v2.0.0 is the first production release, so there is
no prior production line to drop compat code for.*

### Security

- **Bootstrap admin credential no longer in structured logs** — the
  auto-generated bootstrap admin password is now displayed on stdout at
  first start (visible to operators watching `kubectl logs`) but is
  structurally absent from slog emissions. The
  `sharko-initial-admin-secret` Kubernetes Secret remains the
  authoritative retrieval path. Defense-in-depth: a regression test
  asserts the password field cannot appear in the structured-log buffer
  even if the V2-2.4 RedactHandler wrapper is bypassed in a future
  refactor.
  ([#382](https://github.com/MoranWeissman/sharko/pull/382))
- **STRIDE threat model published** — see the V2-6.5 entry under
  "What's new" for the full surface analysis, mitigation inventory,
  and residual-risk gap catalogue.
  ([#381](https://github.com/MoranWeissman/sharko/pull/381))

### Bug fixes

- **`internal/auth/store.go::MaybeLogBootstrapCredential` no longer
  emits the bootstrap admin password as a structured slog attribute.**
  See the entry under "Security" for the full fix shape and
  defense-in-depth regression contract.
  ([#382](https://github.com/MoranWeissman/sharko/pull/382))
