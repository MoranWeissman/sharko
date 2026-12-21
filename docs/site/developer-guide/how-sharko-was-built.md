# How Sharko was built

This page is for readers who want to know where Sharko came from and how it
was made. You do not need to be a contributor. It is a short timeline, a short
description of the method, and some numbers that anyone can count in the repo.

Sharko is built by one maintainer, [Moran Weissman](https://www.linkedin.com/in/moran-weissman/),
working with AI coding agents.

## Timeline

Dates come from the release notes, the GitHub releases page and the dates in
the file names under `docs/design/`. Where a date is not in a public file, it
is not on this page.

| Date | What happened | Where to see it |
|---|---|---|
| 2023-06-11 | The repository [argocd-cluster-addons](https://github.com/MoranWeissman/argocd-cluster-addons) is created on GitHub. It holds ArgoCD ApplicationSets, External Secrets Operator and Helm files for managing addons across clusters. Sharko comes from this earlier project. | The repository's own README and history |
| 2026-04-06 | Version 1.0.0 is running and is tested on a real Kubernetes cluster. | [Implementation plan, V2](https://github.com/MoranWeissman/sharko/blob/main/docs/design/archive/IMPLEMENTATION-PLAN-V2.md) |
| 2026-04-07 | The first dated design documents: V1 design decisions and the secrets provider design. | [Design index](https://github.com/MoranWeissman/sharko/blob/main/docs/design/README.md) |
| 2026-04-16 to 2026-04-20 | Design documents for attribution and permissions, catalog and discovery, and catalog extensibility. | [Design index](https://github.com/MoranWeissman/sharko/blob/main/docs/design/README.md) |
| 2026-06-03 | Version 2.0.0, the first production release. | [Release notes, v2.0.0](../release-notes.md) |
| 2026-07-21 | Version 3.0.0, the first public release. It is now retired. | [Release notes, v3.0.0](../release-notes.md) |
| 2026-07-29 to 2026-08-08 | The v4 product requirements, the v4 data-file format and the v4 threat model. | [Design index](https://github.com/MoranWeissman/sharko/blob/main/docs/design/README.md) |
| 2026-08-27 | The `v4.0.0` tag is created. It was never published. | [Release notes, v4.0.0](../release-notes.md) |
| 2026-10-10 | Version 4.0.5, published from a new, clean copy of the repository. The public Git history starts here. | [Releases](https://github.com/MoranWeissman/sharko/releases) |
| 2026-10-11 to 2026-10-20 | Versions 4.0.6, 4.0.7 and 4.0.8. | [Releases](https://github.com/MoranWeissman/sharko/releases) |
| 2026-12-01 | Version 4.1.0. | [Releases](https://github.com/MoranWeissman/sharko/releases) |
| 2026-12-15 | Versions 4.2.0 and 4.2.1. | [Releases](https://github.com/MoranWeissman/sharko/releases) |

The public history starts at version 4.0.5. The older work is described in the
design documents and the release notes, not in Git history you can browse here.

<!-- TODO(moran): confirm the date of v1.0.0 (the table uses the QA date from the V2 plan), and confirm v2.0.0 (release notes say 2026-06-03). -->
<!-- TODO(moran): confirm how you want to describe the link between argocd-cluster-addons and Sharko. -->

## The method

The maintainer plans first and builds second. The tools are:

- [Claude Code](https://claude.com/claude-code) as the coding agent.
- Planning skills from the [BMAD-METHOD](https://github.com/bmad-code-org/BMAD-METHOD)
  project, which are not stored in this repo.
- A set of role files, one per agent, that hold what is specific to Sharko:
  the Kubernetes and ArgoCD rules, the Git attribution model and the quality
  gates.

Work goes through a loop: a design, epics and stories, an agent that builds one
story, a code review, a security review, tests, and then a merge. Every change
has to pass the same gates in CI. The full description, with one feature
traced from design to code, is in
[docs/ai-workflow/](https://github.com/MoranWeissman/sharko/blob/main/docs/ai-workflow/README.md).
For how a contributor can work with AI, see [Developing with AI](developing-with-ai.md).

## Numbers

These were counted from the repository on 2026-12-21, at the `main` commit
`c54acec3`. That is version 4.2.1 plus six later commits.

| What | Count | How it was counted |
|---|---|---|
| Go test functions | 6,099 | Top-level `func Test...` in `*_test.go` files |
| Go test files | 1,107 | Files named `*_test.go` |
| Go source files (not tests) | 551 | Files named `*.go`, without `_test.go` |
| UI test files | 232 | `*.test.ts` and `*.test.tsx` under `ui/src` |
| End-to-end test files | 60 | All files under `tests/e2e` |
| Documentation pages | 128 | Markdown files under `docs/site` |
| Operator pages | 73 | Markdown files under `docs/site/operator` |
| Design documents | 28 | Markdown files directly in `docs/design/`, counted before they were sorted into `archive/` |
| CI workflows | 14 | Files in `.github/workflows` |
| Public releases | 7 | GitHub releases 4.0.5 to 4.2.1 |
| Commits in the public history | 71 | `git rev-list --count` on that commit |

The counts are of files and functions. They do not say how good the tests are.
