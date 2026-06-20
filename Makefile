PROTO_SRC   := proto/gatekeeper.proto
GEN_DIR     := gen/gatekeeperpb
SERVER_BIN  := bin/server
CLIENT_BIN  := bin/client
GATEWAY_BIN := bin/gateway

.PHONY: proto build run-server run-client \
        run-backend1 run-backend2 run-backend3 \
        run-gateway run-gateway-lc run-client-gw \
        loadtest tidy clean

## proto: generate Go code from the .proto file
proto:
	@mkdir -p $(GEN_DIR)
	protoc \
		--proto_path=proto \
		--go_out=$(GEN_DIR) \
		--go_opt=paths=source_relative \
		--go-grpc_out=$(GEN_DIR) \
		--go-grpc_opt=paths=source_relative \
		$(PROTO_SRC)
	@echo "Proto code generated → $(GEN_DIR)/"

## tidy: sync go.mod / go.sum
tidy:
	go mod tidy

## build: compile server, client, and gateway binaries
build:
	@mkdir -p bin
	go build -o $(SERVER_BIN) ./cmd/server
	go build -o $(CLIENT_BIN) ./cmd/client
	go build -o $(GATEWAY_BIN) ./cmd/gateway
	@echo "Binaries → $(SERVER_BIN)  $(CLIENT_BIN)  $(GATEWAY_BIN)"

## run-server: start a single backend on the default port 50051
run-server:
	go run ./cmd/server

## run-client: call the server directly (default localhost:50051)
run-client:
	go run ./cmd/client

# ── Phase 2: multi-backend + gateway ─────────────────────────────────────────

## run-backend1: gRPC :50061  metrics :51061
run-backend1:
	GATEKEEPER_PORT=50061 go run ./cmd/server

## run-backend2: gRPC :50062  metrics :51062
run-backend2:
	GATEKEEPER_PORT=50062 go run ./cmd/server

## run-backend3: gRPC :50063  metrics :51063
run-backend3:
	GATEKEEPER_PORT=50063 go run ./cmd/server

## run-gateway: gRPC :50060  metrics :9090  strategy=round_robin
run-gateway:
	GATEKEEPER_BACKENDS=localhost:50061,localhost:50062,localhost:50063 \
	GATEKEEPER_PORT=50060 \
	go run ./cmd/gateway

## run-gateway-lc: gRPC :50060  metrics :9090  strategy=least_conn
run-gateway-lc:
	GATEKEEPER_BACKENDS=localhost:50061,localhost:50062,localhost:50063 \
	GATEKEEPER_PORT=50060 \
	GATEKEEPER_LB_STRATEGY=least_conn \
	go run ./cmd/gateway

## run-client-gw: call the gateway on port 50060
run-client-gw:
	GATEKEEPER_ADDR=localhost:50060 go run ./cmd/client

## loadtest: run ghz load test against the gateway (start backends + gateway first)
##   Override defaults:  CONCURRENCY=100 REQUESTS=20000 make loadtest
##   Duration mode:      DURATION=30s make loadtest
loadtest:
	@bash scripts/loadtest.sh

# ─────────────────────────────────────────────────────────────────────────────

## clean: remove generated and compiled artifacts
clean:
	rm -rf $(GEN_DIR) bin
