#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Joystery Ltd
#
# scripts/package.sh build <X.Y.Z> <folder>   makes what `go get` will download for a version, from the last commit
# scripts/package.sh try <X.Y.Z>              installs a version in a new module, builds a program with it and runs it
#
# The go command makes the files of `build`, as it does for the public module proxy, so the folder is a small proxy with
# this one version. The tag that takes is set in a copy of the repository, which is deleted at the end.
# `try` asks the proxy in GOPROXY.
set -euo pipefail

module=github.com/beepyio/beepy-go

fail() { echo "package: $1" >&2; exit 1; }

try() {
  mkdir "$work/user"
  cd "$work/user"
  go mod init example.com/user 2> /dev/null
  cat > main.go <<'PROGRAM'
package main

import (
	"fmt"

	beepy "github.com/beepyio/beepy-go"
)

func main() { fmt.Println(beepy.Version) }
PROGRAM
  go get "$module@v$version"
  [ "$(go list -m all | wc -l)" -eq 2 ] || fail "$module brings other modules with it"
  got="$(go run .)"
  [ "$got" = "$version" ] || fail "$module@v$version says that it is $got"
  echo "$module@v$version can be installed"
}

build() {
  local folder="$1" from
  mkdir -p "$folder"
  folder="$(cd "$folder" && pwd)"
  git clone --quiet --bare . "$work/copy"
  git -C "$work/copy" tag --force "v$version" "$(git rev-parse HEAD)" > /dev/null
  # For these commands only: the module's address on GitHub means the copy.
  GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.file://$work/copy.insteadOf" GIT_CONFIG_VALUE_0="https://$module" \
    GOPRIVATE="$module" GOPROXY=direct go mod download "$module@v$version"
  from="$GOMODCACHE/cache/download/$module/@v"
  mkdir -p "$folder/$module/@v"
  cp "$from/v$version.info" "$from/v$version.mod" "$from/v$version.zip" "$folder/$module/@v/"
  unzip -l "$folder/$module/@v/v$version.zip"
  export GOMODCACHE="$work/new-modules" GOPROXY="file://$folder" GONOSUMDB="$module"
  try
}

command="${1:-}" version="${2:-}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "\"$version\" is not X.Y.Z"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export GOMODCACHE="$work/modules" GOFLAGS=-modcacherw GOWORK=off
case "$command" in
  build) build "${3:?the folder is missing}" ;;
  try) try ;;
  *) fail "say build or try" ;;
esac
