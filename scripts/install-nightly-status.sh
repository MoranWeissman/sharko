#!/usr/bin/env bash
# Prints the last 3 nightly runs of e2e.yml on main and the result of each
# install job in them. The release check reads this: "no failure in the last 3
# nightly runs left without a reason written down".
#
# Usage: install-nightly-status.sh [REPO]     (default MoranWeissman/sharko)
# Needs the gh CLI. When run by the project owner on a machine that has several
# GitHub accounts, give the private account's token:
#   GH_TOKEN=$(gh auth token --user MoranWeissman) scripts/install-nightly-status.sh
set -euo pipefail

repo="${1:-MoranWeissman/sharko}"
runs="$(gh run list --repo "$repo" --workflow e2e.yml --event schedule --branch main --limit 3 \
  --json databaseId,createdAt,conclusion,url)"
count="$(printf '%s' "$runs" | jq 'length')"
if [ "$count" -eq 0 ]; then
  echo "No scheduled runs of e2e.yml on main were found."
  exit 1
fi
bad=0
for i in $(seq 0 $((count - 1))); do
  id="$(printf '%s' "$runs" | jq -r ".[$i].databaseId")"
  echo "Night of $(printf '%s' "$runs" | jq -r ".[$i].createdAt") ($(printf '%s' "$runs" | jq -r ".[$i].conclusion")): $(printf '%s' "$runs" | jq -r ".[$i].url")"
  gh run view "$id" --repo "$repo" --json jobs |
    jq -r '.jobs[] | select(.name | test("^(Install and use|Upgrade from the last release|Setup wizard in a browser)")) | "  \(.conclusion)\t\(.name)"'
  if gh run view "$id" --repo "$repo" --json jobs |
    jq -e '[.jobs[] | select(.name | test("^(Install and use|Upgrade from the last release|Setup wizard in a browser)")) | select(.conclusion != "success")] | length > 0' >/dev/null; then
    bad=1
  fi
done
if [ "$bad" -ne 0 ]; then
  echo
  echo "At least one install job failed in the last 3 nights. Each one needs a fix or a written reason in next-version-list.md."
  exit 1
fi
