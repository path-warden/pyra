#!/bin/sh
# Static, network-free checks for the release packaging contract.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
dockerfile=$root/Dockerfile
lockfile=$root/clients/typescript/package-lock.json

fail() { printf '%s\n' "packaging check: $*" >&2; exit 1; }
[ -f "$dockerfile" ] || fail "Dockerfile is missing"
[ -f "$lockfile" ] || fail "TypeScript package-lock.json is missing"

# Both stages must use versioned, non-floating base tags.
grep -Eq '^FROM golang:1\.25\.5-bookworm AS builder$' "$dockerfile" \
  || fail "builder image is not pinned to golang:1.25.5-bookworm"
grep -Eq '^FROM alpine:3\.22\.1$' "$dockerfile" \
  || fail "runtime image is not pinned to alpine:3.22.1"

# Runtime identity and writable state must be explicit and numeric.
grep -Eq '^USER [0-9]+:[0-9]+$' "$dockerfile" \
  || fail "runtime USER must be a numeric UID:GID"
grep -Eq '^VOLUME .*"/data"' "$dockerfile" \
  || fail "writable /data volume is missing"
grep -Eq '^VOLUME .*"/run/secrets"' "$dockerfile" \
  || fail "runtime TLS secrets volume is missing"
grep -Eq '^EXPOSE 8080$' "$dockerfile" \
  || fail "documented HTTP port 8080 is missing"
grep -Eq '^HEALTHCHECK ' "$dockerfile" \
  || fail "healthcheck is missing"
grep -Eq '/healthz' "$dockerfile" \
  || fail "healthcheck must target /healthz"

# TLS and authentication are supplied only at runtime.
grep -Eq -- '--tls-cert"?,[[:space:]]*"/run/secrets/tls/tls\.crt' "$dockerfile" \
  || fail "mounted TLS certificate path is missing"
grep -Eq -- '--tls-key"?,[[:space:]]*"/run/secrets/tls/tls\.key' "$dockerfile" \
  || fail "mounted TLS key path is missing"
grep -Eq -- '--auth-token-env"?,[[:space:]]*"PYRA_AUTH_TOKEN' "$dockerfile" \
  || fail "runtime auth token environment binding is missing"

# Credentials/configuration must never be supplied by image metadata.
if grep -Eiq '^[[:space:]]*(ARG|ENV)[[:space:]].*(pass(word)?|secret|token|api[_-]?key|credential)' "$dockerfile"; then
  fail "secret-like ARG/ENV metadata found"
fi

# package-lock is committed and npm's lockfile format is explicit, allowing
# client checks/builds to run with npm ci --offline and no dependency drift.
grep -Eq '"lockfileVersion"[[:space:]]*:[[:space:]]*[0-9]+' "$lockfile" \
  || fail "package-lock.json has no lockfileVersion"
grep -Eq '"packages"[[:space:]]*:' "$lockfile" \
  || fail "package-lock.json has no packages section"

printf '%s\n' "packaging checks passed (network-free)"
