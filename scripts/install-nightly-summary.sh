#!/usr/bin/env bash
# Writes one table for the nightly install tests and fails when any of them failed.
#
# Usage: install-nightly-summary.sh NEEDS_JSON [FAILED_STEP_DIR]
#   NEEDS_JSON       a file with the `needs` object of the workflow (`${{ toJSON(needs) }}`),
#                    or - to read it from stdin
#   FAILED_STEP_DIR  optional folder with failed-step-<job>*.txt files, one per failed leg:
#                    the first "STEP n" line that failed
# The table goes to $GITHUB_STEP_SUMMARY when it is set, and always to stdout.
set -euo pipefail

needs_file="${1:-}"
steps_dir="${2:-}"
if [ -z "$needs_file" ]; then
  echo "usage: $0 NEEDS_JSON [FAILED_STEP_DIR]" >&2
  exit 2
fi
if [ "$needs_file" = "-" ]; then
  json="$(cat)"
else
  json="$(cat "$needs_file")"
fi

name_of() {
  case "$1" in
    install-e2e) echo "Install and use (three tests)" ;;
    upgrade-e2e) echo "Upgrade from the last release" ;;
    wizard-e2e) echo "Setup wizard in a browser" ;;
    *) echo "$1" ;;
  esac
}

failed=0
out="$(mktemp)"
trap 'rm -f "$out"' EXIT
{
  echo "### Nightly install tests"
  echo
  echo "| Test | Result | First step that failed |"
  echo "|------|--------|------------------------|"
} >"$out"

jobs="$(printf '%s' "$json" | jq -r 'keys[]')"
if [ -z "$jobs" ]; then
  echo "The needs JSON holds no jobs. Something is wrong with the workflow." >&2
  exit 2
fi
for job in $jobs; do
  result="$(printf '%s' "$json" | jq -r --arg j "$job" '.[$j].result')"
  step="-"
  case "$result" in
    success) shown="passed" ;;
    skipped) shown="skipped (counts as a failure: a nightly run must run every test)"; failed=1 ;;
    cancelled) shown="cancelled"; failed=1 ;;
    *)
      shown="FAILED"
      failed=1
      step=""
      if [ -n "$steps_dir" ]; then
        # One file per failed leg (a matrix job has several): failed-step-<job>*.txt
        for f in "$steps_dir"/failed-step-"$job"*.txt; do
          [ -f "$f" ] || continue
          line="$(head -n 1 "$f" | tr '|' '/')"
          step="${step:+$step ; }$line"
        done
      fi
      [ -n "$step" ] || step="not recorded"
      ;;
  esac
  echo "| $(name_of "$job") | $shown | $step |" >>"$out"
done

cat "$out"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  cat "$out" >>"$GITHUB_STEP_SUMMARY"
fi
if [ "$failed" -ne 0 ]; then
  echo "At least one nightly install test did not pass." >&2
  exit 1
fi
