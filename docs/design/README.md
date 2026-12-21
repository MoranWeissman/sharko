# Design documents

These are the working design documents for Sharko. They are written as the
work happens, so some of them describe an older state of the code. Each line
below has the date, the title and one line on what the file is.

Files in [`archive/`](archive/) are old plans and notes that were replaced
by later work. They are kept as a record, not as current guidance. For how
the whole project was built, see
[How Sharko was built](../site/developer-guide/how-sharko-was-built.md) and
[docs/ai-workflow/](../ai-workflow/README.md).

## Product

- 2026-04-07 — [V1 design decisions](2026-04-07-sharko-v1-design-decisions.md): decisions made during QA testing and brainstorming for the first release.
- 2026-07-29 — [Product requirements, Sharko v4](2026-07-29-prd-sharko-v4.md): the v4 product requirements, with a dated list of amendments.

## Architecture and data formats

- 2026-04-07 — [Secrets provider design](2026-04-07-secrets-provider-design.md): Sharko becomes the control plane for addon secrets.
- 2026-04-16 — [Attribution and permissions model](2026-04-16-attribution-and-permissions-model.md): tiered Git attribution and the scoped-permissions roadmap.
- 2026-04-17 — [v1.21 catalog and discovery](2026-04-17-v1.21-catalog-discovery.md): the catalog, the marketplace, and the add-versus-deploy model.
- 2026-04-20 — [v1.23 catalog extensibility](2026-04-20-v1.23-catalog-extensibility.md): third-party catalogs, signed entries, trusted-source scanning.
- 2026-05-11 — [Cluster-secret reconciler and GitOps stance](2026-05-11-cluster-secret-reconciler-and-gitops-stance.md): discussion that led to the cluster reconciler.
- 2026-05-13 — [Cluster connectivity test redesign](2026-05-13-cluster-connectivity-test-redesign.md): approved redesign of how Sharko tests a cluster connection.
- 2026-07-20 — [Current-state architecture](2026-07-20-current-architecture.md): components, background loops and data flow as of that date.
- 2026-07-30 — [v4 data-file format and settings schema](2026-07-30-v4-data-file-format.md): the files Sharko reads and writes in Git, and how they render.

## Security and threat models

- 2026-06-02 — [Threat model (moved)](2026-06-02-threat-model-v2.md): pointer file, kept so old links still work.
- 2026-08-08 — [Sharko v4 threat model](2026-08-08-threat-model-v4.md): what happens to a secret value, what stops it going elsewhere, what stays the operator's job.

## Implementation plans and audits

- 2026-04-08 — [Comprehensive implementation plan](2026-04-08-comprehensive-implementation-plan.md): open items grouped into phases, with the agent role for each task.
- 2026-05-13 — [Test coverage strategy](2026-05-13-test-coverage-strategy.md): how to widen end-to-end test coverage.
- 2026-07-21 — [Reconciler coverage matrix](2026-07-21-operator-phase0-reconciler-coverage-matrix.md): audit of whether the new reconciler covers everything the old one did.

## Task lists

- 2026-05-12 — [V125 architectural TODOs](2026-05-12-v125-architectural-todos.md): action list that came out of the reconciler discussion.

## Archive

Replaced or one-off files. Dates are not recorded in these files unless stated.

- [Implementation plan, v1.0.0](archive/IMPLEMENTATION-PLAN-V1.md): build plan for the first release, derived from the section documents below.
- [Implementation plan, V2](archive/IMPLEMENTATION-PLAN-V2.md): plan after the first QA run (QA date in the file: 2026-04-06). Replaces the v1.0.0 plan.
- [Remediation plan](archive/REMEDIATION-PLAN.md): gaps between the section documents and the v1.0.0 code.
- [UI branding tasks](archive/UI-BRANDING-TASKS.md): one-off task list for the login page and logo.
- [Event wiring status](archive/TODO-wiring.md): status note on where Kubernetes events are emitted. It used to sit next to the code in `internal/events/`.
- Section documents for v1.0.0 (section 6 does not exist in the repo):
  [1 bootstrap and onboarding](archive/section-1-bootstrap-and-onboarding.md),
  [2 API and auth](archive/section-2-api-and-auth.md),
  [3 templates and secrets](archive/section-3-template-and-secrets.md),
  [4 credential rotation](archive/section-4-credential-rotation.md),
  [5 Git commit flow](archive/section-5-git-commit-flow.md),
  [7 UI write capabilities](archive/section-7-ui-write-capabilities.md),
  [8 init sync verification](archive/section-8-init-sync-verification.md),
  [9 batch and queue](archive/section-9-batch-and-queue.md).
