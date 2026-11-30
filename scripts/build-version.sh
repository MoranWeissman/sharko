#!/bin/sh
# build-version.sh <base-version> <commit> <release>
#
# Prints the version string a build puts in the binary (the number in the
# corner of the UI and in `sharko version`).
#
#   release = "true"  -> the base version as it is, for example 4.1.0. Only a
#                        build of a release tag says this.
#   anything else     -> "<base>-dev+<short commit>", for example
#                        4.0.8-dev+6f7f217. A build from main is not that
#                        release, and it must not look like it.
#                        With no commit (or the word "dev") it is "<base>-dev".
#
# One script, so the Makefile and the Dockerfile cannot disagree.
set -eu

base="${1:-}"
commit="${2:-}"
release="${3:-false}"

if [ -z "$base" ]; then
  echo "build-version.sh: no base version given" >&2
  exit 2
fi

if [ "$release" = "true" ]; then
  printf '%s\n' "$base"
  exit 0
fi

short=$(printf '%s' "$commit" | cut -c1-7)
case "$short" in
  "" | dev) printf '%s-dev\n' "$base" ;;
  *) printf '%s-dev+%s\n' "$base" "$short" ;;
esac
