# GateKeeper

A minimal gRPC access-gate service written in Go.  
**GateService.Check** receives a token + resource and returns `allowed: true/false` with a human-readable message.  
Phase 1 uses an in-memory token policy; no database or cloud required.

---

## Project layout

```
gatekeeper/
├── proto/                  # Protobuf source
│   └── gatekeeper.proto
├── gen/gatekeeperpb/       # Generated Go code (git-ignored, run `make proto`)
├── internal/
│   ├── gate/               # Token-based access policy
│   └── balancer/           # Pluggable load-balancing strategies (Phase 2)
├── cmd/
│   ├── server/             # gRPC backend binary
│   ├── client/             # gRPC client binary
│   └── gateway/            # Load-balancing gateway binary (Phase 2)
├── Makefile
└── go.mod
```

---

## Prerequisites

### 1 — Install protoc (the Protocol Buffer compiler)

```bash
brew install protobuf
```

Verify:

```bash
protoc --version   # libprotoc 26.x or later
```

### 2 — Install the Go code-generation plugins

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
```

Make sure `$(go env GOPATH)/bin` is on your `PATH` (add to `~/.zshrc` if needed):

```bash
export PATH="$PATH:$(go env GOPATH)/bin"
```

---

## Quick start

Run these commands in order from the repo root.

```bash
# 1. Generate Go stubs from the proto file
make proto

# 2. Sync dependencies
make tidy

# 3. Compile server + client binaries
make build

# 4. Start the server (keep this terminal open)
make run-server
# → time=... level=INFO msg="GateKeeper server starting" port=50051 allowed_tokens=2

# 5. In a second terminal — call the server
make run-client
```

### Expected client output

```
[ALLOWED] token="secret-token-alpha" resource="/api/data" — access to "/api/data" granted
[DENIED]  token="bad-token"          resource="/api/data" — access to "/api/data" denied
[ALLOWED] token="secret-token-beta"  resource="/admin/settings" — access to "/admin/settings" granted
```

### Expected server log (for the three calls above)

```
level=INFO msg=check caller=127.0.0.1:... token=secret-token-alpha resource=/api/data allowed=true
level=INFO msg=check caller=127.0.0.1:... token=bad-token          resource=/api/data allowed=false
level=INFO msg=check caller=127.0.0.1:... token=secret-token-beta  resource=/admin/settings allowed=true
```

---

## Configuration

| Env var                      | Default                                              | Description                              |
|------------------------------|------------------------------------------------------|------------------------------------------|
| `GATEKEEPER_PORT`            | `50051` (server) / `50060` (gateway)                 | Port the process listens on              |
| `GATEKEEPER_ADDR`            | `localhost:50051`                                    | Address the client dials                 |
| `GATEKEEPER_BACKENDS`        | _(required for gateway)_                             | Comma-separated list of backend addresses |
| `GATEKEEPER_LB_STRATEGY`     | `round_robin`                                        | Load-balancing strategy (`round_robin` or `least_conn`) |
| `GATEKEEPER_METRICS_PORT`    | `9090` (gateway) / gRPC port + 1000 (backend)        | Port for the Prometheus `/metrics` HTTP endpoint |

```bash
GATEKEEPER_PORT=9000 make run-server
GATEKEEPER_ADDR=localhost:9000 make run-client
```

---

## Makefile targets

| Target               | Description                                              |
|----------------------|----------------------------------------------------------|
| `make proto`         | Generate Go code from `proto/*.proto`                    |
| `make tidy`          | Run `go mod tidy`                                        |
| `make build`         | Compile `bin/server`, `bin/client`, `bin/gateway`        |
| `make run-server`    | Start a single backend on port 50051                     |
| `make run-client`    | Run client against `localhost:50051`                     |
| `make run-backend1`  | Start backend on port 50061                              |
| `make run-backend2`  | Start backend on port 50062                              |
| `make run-backend3`  | Start backend on port 50063                              |
| `make run-gateway`   | Start gateway on port 50060 (round-robin)                |
| `make run-gateway-lc`| Start gateway on port 50060 (least-connections)          |
| `make run-client-gw` | Run client against the gateway (`localhost:50060`)       |
| `make clean`         | Remove `gen/` and `bin/`                                 |

---

## Phase 2 — Custom Load-Balancing Gateway

A gateway sits in front of multiple backend instances and distributes traffic
using a pluggable load-balancing strategy implemented in-process at the gRPC
layer — no Kubernetes, no L4 load balancer.

### Architecture

```
client ──► gateway (:50060)
               │
               ├── backend-1 (:50061)
               ├── backend-2 (:50062)
               └── backend-3 (:50063)
```

The gateway is itself a `GateService` gRPC server, so clients call it exactly
the same way they call a backend — routing is fully transparent.

### Load-balancing strategies

| Strategy | `GATEKEEPER_LB_STRATEGY` | Behaviour |
|---|---|---|
| Round-robin _(default)_ | `round_robin` | Rotates through backends in order using an atomic counter — zero lock contention. |
| Least-connections | `least_conn` | Tracks in-flight RPCs per backend; always picks the least busy. A mutex makes the select+increment step atomic across concurrent callers. |

### Failover

If the primary backend returns an error (crash, network drop, etc.) the gateway
immediately tries every remaining backend in list order, logging each attempt.
If all backends fail the caller receives `codes.Unavailable`.

### Running the full Phase 2 stack

Open **5 terminals** from the repo root:

```bash
# Terminal 1 — backend-1
make run-backend1

# Terminal 2 — backend-2
make run-backend2

# Terminal 3 — backend-3
make run-backend3

# Terminal 4 — gateway (round-robin by default)
make run-gateway

# Terminal 5 — fire the client against the gateway, repeat to watch distribution
make run-client-gw
make run-client-gw
make run-client-gw
make run-client-gw
make run-client-gw
make run-client-gw
```

Each `make run-client-gw` sends 3 Check RPCs. The gateway terminal prints
a routing line per RPC, e.g.:

```
level=INFO msg="routing request" backend=localhost:50061 strategy=round_robin token=secret-token-alpha resource=/api/data
level=INFO msg="routing request" backend=localhost:50062 strategy=round_robin token=bad-token           resource=/api/data
level=INFO msg="routing request" backend=localhost:50063 strategy=round_robin token=secret-token-beta  resource=/admin/settings
```

After 6 runs (18 RPCs total) each backend will have received exactly 6 requests
with round-robin. Each backend terminal shows its own share of the traffic.

**To use least-connections instead:**

```bash
# Stop the running gateway, then:
make run-gateway-lc
```

With least-connections you will see the gateway route to whichever backend has
the fewest in-flight requests at the moment of selection — useful when requests
have variable latency.

---

## Phase 3 — Prometheus Metrics

Every process exposes a `/metrics` HTTP endpoint in Prometheus text format,
served concurrently with its gRPC port so observability never blocks the hot path.

### Metrics endpoints

| Process     | gRPC port | Metrics port | Default URL              |
|-------------|-----------|--------------|--------------------------|
| gateway     | 50060     | 9090         | `http://localhost:9090/metrics` |
| backend-1   | 50061     | 51061        | `http://localhost:51061/metrics` |
| backend-2   | 50062     | 51062        | `http://localhost:51062/metrics` |
| backend-3   | 50063     | 51063        | `http://localhost:51063/metrics` |

Backend metrics port is `GATEKEEPER_PORT + 1000` by default, or override with
`GATEKEEPER_METRICS_PORT`.

### Gateway metrics

| Metric | Type | Labels | Description |
|---|---|---|---|
| `gatekeeper_requests_total` | Counter | `backend`, `result` (allowed/denied/error), `strategy` | Every proxied Check RPC |
| `gatekeeper_request_duration_seconds` | Histogram | `backend`, `strategy` | Full proxy round-trip latency — use for P50/P95/P99 |
| `gatekeeper_backend_inflight` | Gauge | `backend` | In-flight RPCs to each backend right now |
| `gatekeeper_failovers_total` | Counter | `backend`, `strategy` | Failover events (primary backend errors) |

### Backend metrics

| Metric | Type | Labels | Description |
|---|---|---|---|
| `gatekeeper_backend_checks_total` | Counter | `result` (allowed/denied/error) | Every Check RPC handled |
| `gatekeeper_backend_check_duration_seconds` | Histogram | — | Handler latency — use for P50/P95/P99 |

Histogram buckets for both: `1ms 2.5ms 5ms 10ms 25ms 50ms 100ms 250ms 500ms 1s`.

### Running and scraping metrics

Start the stack (Terminals 1–4 from Phase 2), then in a fifth terminal:

```bash
# Send some traffic through the gateway
make run-client-gw
make run-client-gw
make run-client-gw

# Scrape the gateway's /metrics endpoint
curl -s http://localhost:9090/metrics | grep gatekeeper
```

### Example /metrics output (gateway after a few requests)

```
# HELP gatekeeper_backend_inflight In-flight Check RPCs currently dispatched to each backend.
# TYPE gatekeeper_backend_inflight gauge
gatekeeper_backend_inflight{backend="localhost:50061"} 0
gatekeeper_backend_inflight{backend="localhost:50062"} 0
gatekeeper_backend_inflight{backend="localhost:50063"} 0

# HELP gatekeeper_failovers_total Times a primary backend failed and the gateway fell over to another.
# TYPE gatekeeper_failovers_total counter
# (empty until a backend goes down)

# HELP gatekeeper_request_duration_seconds Full proxy round-trip latency of Check RPCs (enables P50/P95/P99 computation).
# TYPE gatekeeper_request_duration_seconds histogram
gatekeeper_request_duration_seconds_bucket{backend="localhost:50061",strategy="round_robin",le="0.001"} 2
gatekeeper_request_duration_seconds_bucket{backend="localhost:50061",strategy="round_robin",le="0.0025"} 3
gatekeeper_request_duration_seconds_bucket{backend="localhost:50061",strategy="round_robin",le="0.005"} 3
gatekeeper_request_duration_seconds_bucket{backend="localhost:50061",strategy="round_robin",le="0.01"} 3
...
gatekeeper_request_duration_seconds_bucket{backend="localhost:50061",strategy="round_robin",le="+Inf"} 3
gatekeeper_request_duration_seconds_sum{backend="localhost:50061",strategy="round_robin"} 0.003241
gatekeeper_request_duration_seconds_count{backend="localhost:50061",strategy="round_robin"} 3

# HELP gatekeeper_requests_total Total Check RPCs proxied by the gateway, labeled by backend, result, and lb strategy.
# TYPE gatekeeper_requests_total counter
gatekeeper_requests_total{backend="localhost:50061",result="allowed",strategy="round_robin"} 1
gatekeeper_requests_total{backend="localhost:50061",result="denied",strategy="round_robin"} 1
gatekeeper_requests_total{backend="localhost:50061",result="allowed",strategy="round_robin"} 1
```

### Computing P99 in PromQL (when scraped by Prometheus)

```promql
# P99 gateway proxy latency over the last 5 minutes
histogram_quantile(0.99,
  rate(gatekeeper_request_duration_seconds_bucket[5m])
)

# P95 per backend
histogram_quantile(0.95,
  rate(gatekeeper_request_duration_seconds_bucket[5m])
) by (backend)
```

The histogram buckets recorded here feed directly into Phase 4 load testing,
where we'll use these quantiles to establish latency baselines and SLO targets.

---

## Phase 4 — Load Testing & Performance

[ghz](https://ghz.sh) is used to drive real gRPC load through the gateway with
configurable concurrency and request count, measuring throughput and latency
percentiles (P50/P95/P99) on the live round-robin balancer.

### Prerequisites

```bash
brew install ghz
ghz --version   # 0.110.0 or later
```

### Running the load test

**Step 1 — start the full stack** (4 terminals, same as Phase 2):

```bash
make run-backend1   # gRPC :50061
make run-backend2   # gRPC :50062
make run-backend3   # gRPC :50063
make run-gateway    # gRPC :50060  (round-robin across the three backends)
```

**Step 2 — run the load test** (fifth terminal):

```bash
make loadtest
```

Defaults: **50 concurrent workers**, **10 000 total requests**, 5 s per-call
timeout, target `localhost:50060`.

### Overriding defaults

```bash
# More load
CONCURRENCY=100 REQUESTS=50000 make loadtest

# Fixed-duration mode instead of fixed request count
DURATION=30s make loadtest

# Hit a different address
GATEWAY=localhost:50060 CONCURRENCY=25 make loadtest
```

### Reading the output

```
Summary:
  Count:          10000
  Total:          1.94 s
  Slowest:        74.81 ms
  Fastest:         0.16 ms
  Average:         9.52 ms
  Requests/sec:  5154.32        ← throughput

Latency distribution:
  10 % in  0.24 ms
  25 % in  0.29 ms
  50 % in  0.36 ms   ← P50  half of requests faster than this
  75 % in  0.46 ms
  90 % in  0.57 ms
  95 % in  0.71 ms   ← P95  95 % of requests faster than this
  99 % in 73.28 ms   ← P99  the worst 1 % (tail latency)

Status code distribution:
  [OK]   10000 responses   ← all requests succeeded
```

**Throughput** (`Requests/sec`) — how many Check RPCs the gateway can proxy per
second across the three backends under this concurrency level.

**P50** — the median latency; typical user experience.

**P99** — the tail latency; what the slowest 1 % of callers see. For gRPC on
loopback this is dominated by goroutine scheduling and OS jitter, not network.
A large gap between P95 and P99 (as seen above) is normal for a cold local run;
it narrows after a warm-up period.

### Honest framing — local vs. production numbers

All measurements run on the same laptop over the loopback interface
(`localhost`). Numbers reflect:

- **No network RTT** — real deployments add 0.5–50 ms depending on topology.
- **No CPU contention from other services** — a shared cluster will see higher
  tail latency under concurrent load.
- **`go run` startup overhead** — use `make build` + the compiled binaries for
  stable benchmark-to-benchmark comparisons.
- **GC pauses** — Go's garbage collector can spike P99 by 1–5 ms on a loaded
  process; use `GOGC=off` or tune `GOMEMLIMIT` if you need tight P99 bounds.

These numbers establish a **local baseline**, not a production claim.

### Cross-checking with Prometheus

While the load test runs, the gateway exposes live histogram data at
`http://localhost:9090/metrics`. After the run you can compare ghz's reported
P99 with the PromQL computation:

```bash
# 1. Scrape the raw buckets
curl -s http://localhost:9090/metrics | grep gatekeeper_request_duration

# 2. In a Prometheus UI / recording rule (PromQL):
histogram_quantile(0.99,
  rate(gatekeeper_request_duration_seconds_bucket[1m])
)
```

The two P99 values should agree within the bucket resolution (the nearest
bucket boundary above the true quantile). Any divergence larger than one bucket
width indicates the Prometheus scrape interval missed a burst — tighten the
scrape interval or widen the load test duration.

### Makefile reference

| Command | What it does |
|---|---|
| `make loadtest` | 50 workers × 10 000 requests at `localhost:50060` |
| `CONCURRENCY=N REQUESTS=M make loadtest` | Custom concurrency / request count |
| `DURATION=30s make loadtest` | Time-bounded run instead of fixed count |
