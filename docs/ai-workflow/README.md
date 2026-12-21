# How Sharko is built with AI agents

This is the working method behind Sharko, written for people who want to see
the process and not only the result. For the story and the dates, read
[How Sharko was built](../site/developer-guide/how-sharko-was-built.md).

## The setup

- **Claude Code** is the coding agent. The maintainer talks to one main chat.
  That chat plans, hands work to other agents, and checks what comes back. It
  does not write code itself.
- **BMAD-METHOD** gives the planning and review skills: product brief, PRD,
  architecture, epics and stories, sprint planning, story execution, code
  review, retrospective. The project is at
  [github.com/bmad-code-org/BMAD-METHOD](https://github.com/bmad-code-org/BMAD-METHOD)
  (MIT license). The maintainer's local install is version 6.2.2, taken from its
  install manifest. The skills are not stored in this repo.
- **A team of role files**, one per agent. BMAD decides the process. The role
  files hold what is specific to Sharko, so an agent does not give generic
  answers. Every agent is given its role file when it is started.

## The loop

1. Write a brief, then a PRD, when the work is big enough to need one.
2. Write the architecture or a design document, and lock the decisions.
3. Break the design into epics and stories, each with acceptance criteria.
4. Plan the sprint: pick the stories and put them in order.
5. Hand one story to a dev agent, with the plan and its role file.
6. Review the change twice: a code review and a security review.
7. Run the tests and the quality gates.
8. Merge when the gates and the review are clean.

### One example, from design to code: catalog extensibility (v1.23)

v1.23 let an operator add third-party add-on catalogs and verify signed
entries. Here is what each step left behind.

| Step | What exists | Public? |
|---|---|---|
| Brief and PRD | None for this feature. The design document did that job. | |
| Design | [Catalog extensibility design](../design/2026-04-20-v1.23-catalog-extensibility.md), dated 2026-04-20 | Yes |
| Epics and stories | An epics file dated 2026-04-20 that splits the design into three epics | No, kept locally |
| Dev agent | A story file for the merge rule, dispatched 2026-04-21. The result is [`merger.go`](../../internal/catalog/sources/merger.go) and its [tests](../../internal/catalog/sources/merger_test.go) | The code, yes. The story file, no |
| Code review | A review dated 2026-04-26. It found that the force-refresh endpoint did not check for an admin | No, kept locally |
| Security review | A security review dated 2026-04-26 | No, kept locally |
| Fix | A fix story dated 2026-04-28 for the missing admin check. The result is the check in [`catalog_sources_refresh.go`](../../internal/api/catalog_sources_refresh.go) and the tests that deny a viewer and an operator, in [`catalog_sources_refresh_test.go`](../../internal/api/catalog_sources_refresh_test.go) | The code, yes. The story file, no |
| Docs | [Trust policy](../site/operator/catalog-trust-policy.md) and the [catalog scan runbook](../site/developer-guide/catalog-scan-runbook.md) | Yes |
| Merge | The pull requests for this work were made before the public history starts (v4.0.5). They cannot be opened here. | No |

The same loop is visible in public in a later change, [pull request #52](https://github.com/MoranWeissman/sharko/pull/52).
Its commit message says what a walk of the product found, and that a review
then found the first fix drifted from the settled design, so the change was
reverted to match it.

<!-- TODO(moran): when you approve the sample files, add them to docs/ai-workflow/examples/ and link them in the table above. -->

## The agent roster

The role files live in the maintainer's local setup. This is what each agent is for.

| Agent | Role | Responsible for |
|---|---|---|
| tech-lead | Orchestrator | Reads the request, runs the planning, hands out stories, checks the result. Never writes code. |
| product-manager | Product | Product vision, what users need, what to build first. |
| project-manager | Progress | Tracks the build order, sprint status and quality gates. |
| architect | Design | Package layout, interfaces, which package may depend on which. |
| implementer | Builder | Writes code from a plan, following the project's patterns. |
| go-expert | Go | Hard Go work: interfaces, concurrency, testing, standard library. |
| k8s-expert | Kubernetes | ArgoCD, Helm, cluster providers, ApplicationSets. |
| frontend-expert | UI | The React UI, shadcn/ui, Vite, TypeScript. |
| test-engineer | Tests | Writes tests, knows the mock patterns, tracks coverage gaps. |
| devops-agent | Delivery | CI, Makefile, Docker, the Helm chart, GitHub Actions, releases. |
| docs-writer | Docs | User guides, API reference, design documents and the role files themselves. |
| code-reviewer | Review | Looks for bugs, security problems and broken contracts. |
| security-auditor | Security | Security sweep, forbidden content, authentication checks. |

<!-- TODO(moran): approve the sanitized copies of the role files, then add them to docs/ai-workflow/agents/ and link each row. -->

## Sample sprint artifacts

<!-- TODO(moran): approve 2 or 3 sample artifacts (a plan, a story, a review or retrospective) and add them to docs/ai-workflow/examples/. -->

## What worked and what didn't

- TODO(moran): what worked.
- TODO(moran): what did not work, and what you changed.
- TODO(moran): where an agent got it wrong and a gate or a review caught it.
- TODO(moran): what you would do differently.
