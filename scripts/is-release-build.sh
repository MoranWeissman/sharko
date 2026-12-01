#!/bin/sh
# is-release-build.sh <version>
#
# Prints "true" when the tag v<version> (for example v4.1.0) points at HEAD,
# and "false" otherwise. Only the build of that release tag is a release build.
# Any other tag on the commit (a test tag, a stray tag) does not count, so a
# build from main never says the plain number by accident.
set -eu

version="${1:-}"
if [ -z "$version" ]; then
  echo "is-release-build.sh: no version given" >&2
  exit 2
fi

if git tag --points-at HEAD 2>/dev/null | grep -qx "v$version"; then
  echo true
else
  echo false
fi
