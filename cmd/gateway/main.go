package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/likhithy99/gatekeeper/gen/gatekeeperpb"
	"github.com/likhithy99/gatekeeper/internal/balancer"
)

var durationBuckets = []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1}

type gwMetrics struct {
	requests  *prometheus.CounterVec
	duration  *prometheus.HistogramVec
	inflight  *prometheus.GaugeVec
	failovers *prometheus.CounterVec
}

func newGWMetrics() *gwMetrics {
	return &gwMetrics{
		requests: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "gatekeeper_requests_total",
			Help: "Total Check RPCs proxied by the gateway, labeled by backend, result, and lb strategy.",
		}, []string{"backend", "result", "strategy"}),

		duration: promauto.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gatekeeper_request_duration_seconds",
			Help:    "Full proxy round-trip latency of Check RPCs (enables P50/P95/P99 computation).",
			Buckets: durationBuckets,
		}, []string{"backend", "strategy"}),

		inflight: promauto.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gatekeeper_backend_inflight",
			Help: "In-flight Check RPCs currently dispatched to each backend.",
		}, []string{"backend"}),

		failovers: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "gatekeeper_failovers_total",
			Help: "Times a primary backend failed and the gateway fell over to another.",
		}, []string{"backend", "strategy"}),
	}
}

type backendConn struct {
	addr   string
	client pb.GateServiceClient
}

type gateway struct {
	pb.UnimplementedGateServiceServer
	backends []*backendConn
	byAddr   map[string]*backendConn
	lb       balancer.Balancer
	strategy string
	metrics  *gwMetrics
}

func (g *gateway) Check(ctx context.Context, req *pb.CheckRequest) (*pb.CheckResponse, error) {
	start := time.Now()
	b := g.lb.Next()
	bc := g.byAddr[b.Addr]

	slog.Info("routing request",
		"backend", b.Addr,
		"strategy", g.strategy,
		"token", req.Token,
		"resource", req.Resource,
	)

	g.metrics.inflight.WithLabelValues(b.Addr).Inc()
	ctx2, cancel := context.WithTimeout(ctx, 3*time.Second)
	resp, err := bc.client.Check(ctx2, req)
	cancel()
	g.lb.Done(b)
	g.metrics.inflight.WithLabelValues(b.Addr).Dec()

	if err == nil {
		g.recordRequest(b.Addr, resp.Allowed, start)
		return resp, nil
	}

	// Primary backend failed — record failover and try remaining backends.
	slog.Warn("primary backend unavailable, trying failover",
		"failed_backend", b.Addr,
		"err", err,
	)
	g.metrics.failovers.WithLabelValues(b.Addr, g.strategy).Inc()

	for _, fallback := range g.backends {
		if fallback.addr == b.Addr {
			continue
		}
		slog.Info("failover attempt", "backend", fallback.addr)

		g.metrics.inflight.WithLabelValues(fallback.addr).Inc()
		ctx3, cancel := context.WithTimeout(ctx, 3*time.Second)
		resp, err = fallback.client.Check(ctx3, req)
		cancel()
		g.metrics.inflight.WithLabelValues(fallback.addr).Dec()

		if err == nil {
			g.recordRequest(fallback.addr, resp.Allowed, start)
			return resp, nil
		}
		slog.Warn("failover backend unavailable", "backend", fallback.addr, "err", err)
	}

	// All backends failed — record against the primary backend that was chosen.
	g.metrics.duration.WithLabelValues(b.Addr, g.strategy).Observe(time.Since(start).Seconds())
	g.metrics.requests.WithLabelValues(b.Addr, "error", g.strategy).Inc()

	slog.Error("all backends unavailable")
	return nil, status.Errorf(codes.Unavailable, "all backends unavailable")
}

func (g *gateway) recordRequest(addr string, allowed bool, start time.Time) {
	result := "denied"
	if allowed {
		result = "allowed"
	}
	g.metrics.duration.WithLabelValues(addr, g.strategy).Observe(time.Since(start).Seconds())
	g.metrics.requests.WithLabelValues(addr, result, g.strategy).Inc()
}

func main() {
	backendsEnv := os.Getenv("GATEKEEPER_BACKENDS")
	if backendsEnv == "" {
		slog.Error("GATEKEEPER_BACKENDS must be set (e.g. localhost:50061,localhost:50062,localhost:50063)")
		os.Exit(1)
	}

	addrs := strings.Split(backendsEnv, ",")
	for i, a := range addrs {
		addrs[i] = strings.TrimSpace(a)
	}
	if len(addrs) == 0 || addrs[0] == "" {
		slog.Error("GATEKEEPER_BACKENDS must contain at least one address")
		os.Exit(1)
	}

	strategy := os.Getenv("GATEKEEPER_LB_STRATEGY")
	if strategy == "" {
		strategy = "round_robin"
	}

	lb, err := balancer.New(strategy, addrs)
	if err != nil {
		slog.Error("invalid lb strategy", "err", err)
		os.Exit(1)
	}

	backends := make([]*backendConn, 0, len(addrs))
	byAddr := make(map[string]*backendConn, len(addrs))
	for _, addr := range addrs {
		conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			slog.Error("failed to create backend connection", "addr", addr, "err", err)
			os.Exit(1)
		}
		bc := &backendConn{
			addr:   addr,
			client: pb.NewGateServiceClient(conn),
		}
		backends = append(backends, bc)
		byAddr[addr] = bc
	}

	port := os.Getenv("GATEKEEPER_PORT")
	if port == "" {
		port = "50060"
	}

	metricsPort := os.Getenv("GATEKEEPER_METRICS_PORT")
	if metricsPort == "" {
		metricsPort = "9090"
	}

	gw := &gateway{
		backends: backends,
		byAddr:   byAddr,
		lb:       lb,
		strategy: strategy,
		metrics:  newGWMetrics(),
	}

	// Serve /metrics on a dedicated HTTP port, concurrently with gRPC.
	go func() {
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.Handler())
		slog.Info("gateway metrics server starting", "port", metricsPort)
		if err := http.ListenAndServe(":"+metricsPort, mux); err != nil {
			slog.Error("metrics server failed", "err", err)
		}
	}()

	lis, err := net.Listen("tcp", ":"+port)
	if err != nil {
		slog.Error("failed to listen", "port", port, "err", err)
		os.Exit(1)
	}

	grpcServer := grpc.NewServer()
	pb.RegisterGateServiceServer(grpcServer, gw)

	slog.Info("GateKeeper gateway starting",
		"port", port,
		"metrics_port", metricsPort,
		"backends", addrs,
		"strategy", strategy,
	)

	if err := grpcServer.Serve(lis); err != nil {
		slog.Error("gateway serve failed", "err", err)
		os.Exit(1)
	}
}
