#!/usr/bin/env bash
# Smoke test of the running service. Usage: smoke.sh [address] (default http://localhost:8080)
set -euo pipefail

base=${1:-http://localhost:8080}

check() {
  local path=$1 want=$2 got
  got=$(curl -s -o /dev/null -w '%{http_code}' "$base$path")
  if [ "$got" != "$want" ]; then
    echo "FAIL $path: expected $want, got $got" >&2
    exit 1
  fi
  echo "ok   $path ($got)"
}

check /healthz 200
check / 200
check /api/v1/titles 200
check /api/v1/filters 200
check /api/v1/tags 200
check /api/v1/openapi.yaml 200
check /pick.html 200
check /diag.html 200
check /admin/login 200
check /api/v1/admin/stats 401
check /admin/titles 303
echo "Smoke test passed."
