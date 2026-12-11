# Git Attribution

Every change Sharko makes lands as a Git commit in your GitOps repo. Sharko surfaces who triggered each change in three ways: the commit author, a `Co-authored-by:` trailer, and an attribution icon in the audit log.

## How it works

Every change you make that writes to Git is credited to you the same way. That covers turning an addon on or off on a cluster (with or without values), upgrading an addon, registering, adopting or removing a cluster, editing an addon's catalog entry, and editing Helm values.

| You have a personal token? | Token used | Pull request opened by | Commit author | Co-authored-by trailer |
|------|------------|------|---------------|------------------------|
| Yes | Your personal token | You | You | (none — you're already the author) |
| No | Service token (fallback) | The service account | `Sharko Bot` | You |

So with a personal token, Git shows your name on the pull request and the commit. Without one, the change goes out as the service account and names you in a `Co-authored-by:` line, and Sharko tells you so (see [When the UX nudge appears](#when-the-ux-nudge-appears)).

Sharko still sorts actions into two tiers in Activity History (the `tier` field): **Tier 1** for operational actions (clusters, addon on/off, upgrades) and **Tier 2** for configuration changes (catalog entries, values). The tier no longer changes whose name goes on the commit.

Two kinds of commit name no person: the first-time setup of a new repo, and the follow-up work Sharko does on its own after a pull request merges. Both commit as `Sharko Bot`.

## Setting up your personal GitHub PAT

1. Open **Settings → My Account**.
2. Generate a GitHub Personal Access Token with `repo` scope (or fine-grained equivalent: contents read/write, pull requests read/write) on the GitOps repository.
3. Paste it into the **Personal GitHub Token** field and click **Save token**.
4. Saving the token also tests it, and the page shows the answer, for example "Token saved. Token valid (GitHub login: <you>)". If the test fails, you see "Token saved, but the test failed: <the reason>". The token stays saved either way. **Test** is still there if you want to check it again later.

Your token is encrypted at rest using the same encryption key as Sharko's connection store. It is never returned to the UI after saving — only a `Token configured` indicator is shown.

To remove your token, click **Remove** in the same section. After removal, your changes fall back to the service account with a co-author trailer.

## Reading Activity History

The Activity History table includes an **Attr.** (attribution) icon column:

| Icon | `attribution_mode` | What it means |
|------|--------------------|---------------|
| Key (gray) | `service` | Service token used — no human identified (e.g. background webhooks) |
| Users (amber) | `co_author` | Service token used; you appear as a `Co-authored-by:` trailer |
| User (green) | `per_user` | Your personal PAT was used — the commit is authored by you in Git |

Hover any icon for a tooltip explanation.

## When the UX nudge appears

If you make a change that writes to Git without a personal token, the API answer is wrapped as `{"result": <the usual answer>, "attribution_warning": "no_per_user_pat"}`. The command line prints a note saying the pull request used Sharko's shared Git credential. Screens that edit the catalog or values show a yellow banner near the action, with a link to **Settings → My Account** to fix it for next time. The action still succeeds — the nudge is informational.

## Why bother?

- **`git blame` works.** Changes that landed using your personal token show your name in `git blame`, so post-incident debugging ("who set replicaCount to 100?") works the natural way.
- **PR review attribution.** With per-user PATs, the GitHub PR shows your avatar instead of `Sharko Bot`'s.
- **Compliance.** Every Activity History entry carries an attribution mode — but Sharko's activity feed only holds entries **since Sharko started** (it lives in memory and empties on restart, see [Activity History Retention Model](../operator/audit-log.md)). For a question like "who changed this addon catalog last quarter", Git history is the durable record, and per-user attribution is what makes it answer with a real name.

For the full design rationale, see `docs/design/2026-04-16-attribution-and-permissions-model.md`.
