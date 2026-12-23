#!/usr/bin/env bash
set -euo pipefail

version=$1
addr=127.0.0.1:18080
dir=$(mktemp -d)
printf 'listen: %s\ndata_dir: %s\n' "$addr" "$dir/data" > "$dir/aludel.yaml"

target/aludel serve -config "$dir/aludel.yaml" > "$dir/server.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$dir"' EXIT

for _ in $(seq 50); do
  curl -sf -o /dev/null -X POST -H 'Content-Type: application/json' -d '{}' \
    "http://$addr/aludel.v1.ServerService/GetServerInfo" && break
  sleep 0.1
done

out=$(target/debug/aludel-cli --server "http://$addr" version 2>&1) || {
  echo "$out"
  cat "$dir/server.log"
  exit 1
}
echo "$out"
test "$out" = "$(printf 'client %s\nserver %s' "$version" "$version")"

if out=$(ALUDEL_ACCESS_TOKEN=invalid target/debug/aludel-cli --server "http://$addr" whoami 2>&1); then
  echo "invalid token accepted: $out"
  exit 1
fi
grep -q unauthenticated <<< "$out"

read -r token user device < <(go -C server run ./internal/store/storetest/seed "$dir/data/aludel.db")

out=$(ALUDEL_ACCESS_TOKEN=$token target/debug/aludel-cli --server "http://$addr" whoami 2>&1) || {
  echo "$out"
  cat "$dir/server.log"
  exit 1
}
echo "$out"
test "$out" = "$(printf 'user %s owner\ndevice %s laptop' "$user" "$device")"

out=$(ALUDEL_ACCESS_TOKEN=$token target/debug/aludel-cli --server "http://$addr" ls 2>&1) || {
  echo "$out"
  cat "$dir/server.log"
  exit 1
}
test -z "$out"

if out=$(ALUDEL_ACCESS_TOKEN=$token target/debug/aludel-cli --server "http://$addr" ls missing 2>&1); then
  echo "missing path listed: $out"
  exit 1
fi
echo "$out"
grep -q missing <<< "$out"

cli() {
  ALUDEL_ACCESS_TOKEN=$token target/debug/aludel-cli --server "http://$addr" "$@" 2>&1
}

expect() {
  local want=$1 out
  shift
  out=$(cli "$@") || {
    echo "$*: $out"
    cat "$dir/server.log"
    exit 1
  }
  test "$out" = "$want" || {
    echo "$*: got $out, want $want"
    exit 1
  }
}

reject() {
  local want=$1 out
  shift
  if out=$(cli "$@"); then
    echo "$* succeeded: $out"
    exit 1
  fi
  echo "$out"
  grep -q "$want" <<< "$out"
}

expect '' mkdir Docs
expect '' mkdir Docs/2026
expect 'Docs/' ls
expect '2026/' ls Docs
files=$(echo "$dir"/data/spaces/*/files)
test -d "$files/Docs/2026"
reject 'already taken' mkdir docs
reject 'Missing: not found' mkdir Missing/2026
reject 'no folder name' mkdir ''
reject 'no folder name' mkdir /
reject usage mkdir
reject usage mkdir a b
expect 'renamed "a:b" to "a_b"' mkdir a:b
expect "$(printf 'a_b/\nDocs/')" ls
test -d "$files/a_b"

out=$(target/aludel admin users -config "$dir/aludel.yaml")
echo "$out"
grep -q "^$user " <<< "$out"
grep -q octocat <<< "$out"

target/aludel migrate -config "$dir/aludel.yaml"
