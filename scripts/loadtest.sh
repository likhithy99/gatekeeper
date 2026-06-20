#!/usr/bin/env bash
# Run a ghz load test against the GateKeeper gateway's Check RPC.
#
# Environment variables (all optional):
#   GATEWAY      target address          (default: localhost:50060)
#   CONCURRENCY  parallel workers        (default: 50)
#   REQUESTS     total requests to send  (default: 10000)
#   DURATION     run for a fixed time instead of a fixed count
#                e.g. DURATION=30s overrides REQUESTS
#   TIMEOUT      per-call deadline       (default: 5s)
set -euo pipefail

if ! command -v ghz &>/dev/null; then
    echo "ghz not found — install with: brew install ghz" >&2
    exit 1
fi

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PROTO="$REPO_ROOT/proto/gatekeeper.proto"

GATEWAY="${GATEWAY:-localhost:50060}"
CONCURRENCY="${CONCURRENCY:-50}"
REQUESTS="${REQUESTS:-10000}"
DURATION="${DURATION:-}"
TIMEOUT="${TIMEOUT:-5s}"

echo "┌─────────────────────────────────────────────────────┐"
echo "│           GateKeeper — ghz load test                │"
echo "├─────────────────────────────────────────────────────┤"
printf "│  target      : %-36s│\n" "$GATEWAY"
printf "│  method      : %-36s│\n" "gatekeeper.v1.GateService/Check"
printf "│  concurrency : %-36s│\n" "$CONCURRENCY workers"
if [[ -n "$DURATION" ]]; then
    printf "│  mode        : %-36s│\n" "duration=$DURATION"
else
    printf "│  mode        : %-36s│\n" "requests=$REQUESTS"
fi
printf "│  per-call    : %-36s│\n" "timeout=$TIMEOUT"
echo "└─────────────────────────────────────────────────────┘"
echo ""

# Build the count/duration flag set.
if [[ -n "$DURATION" ]]; then
    COUNT_FLAGS=(-z "$DURATION")
else
    COUNT_FLAGS=(-n "$REQUESTS")
fi

ghz \
    --insecure \
    --proto "$PROTO" \
    --call gatekeeper.v1.GateService/Check \
    --data '{"token":"secret-token-alpha","resource":"/api/data"}' \
    -c "$CONCURRENCY" \
    "${COUNT_FLAGS[@]}" \
    -t "$TIMEOUT" \
    "$GATEWAY"
