package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	pb "github.com/likhithy99/gatekeeper/gen/gatekeeperpb"
	"github.com/likhithy99/gatekeeper/internal/gate"
)

var checkBuckets = []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1}

type srvMetrics struct {
	checks   *prometheus.CounterVec
	duration prometheus.Histogram
}

func newSrvMetrics() *srvMetrics {
	return &srvMetrics{
		checks: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "gatekeeper_backend_checks_total",
			Help: "Total Check RPCs handled by this backend instance, labeled by result.",
		}, []string{"result"}),

		duration: promauto.NewHistogram(prometheus.HistogramOpts{
			Name:    "gatekeeper_backend_check_duration_seconds",
			Help:    "Latency of Check RPC handling on the backend (enables P50/P95/P99 computation).",
			Buckets: checkBuckets,
		}),
	}
}

// server implements pb.GateServiceServer.
type server struct {
	pb.UnimplementedGateServiceServer
	policy  *gate.Policy
	metrics *srvMetrics
}

func (s *server) Check(ctx context.Context, req *pb.CheckRequest) (*pb.CheckResponse, error) {
	start := time.Now()
	result := "error"
	defer func() {
		s.metrics.duration.Observe(time.Since(start).Seconds())
		s.metrics.checks.WithLabelValues(result).Inc()
	}()

	if req.Token == "" {
		return nil, status.Error(codes.InvalidArgument, "token must not be empty")
	}
	if req.Resource == "" {
		return nil, status.Error(codes.InvalidArgument, "resource must not be empty")
	}

	caller := "unknown"
	if p, ok := peer.FromContext(ctx); ok {
		caller = p.Addr.String()
	}

	allowed := s.policy.Allow(req.Token, req.Resource)
	if allowed {
		result = "allowed"
	} else {
		result = "denied"
	}

	msg := fmt.Sprintf("access to %q denied", req.Resource)
	if allowed {
		msg = fmt.Sprintf("access to %q granted", req.Resource)
	}

	slog.Info("check",
		"caller", caller,
		"token", req.Token,
		"resource", req.Resource,
		"allowed", allowed,
	)

	return &pb.CheckResponse{Allowed: allowed, Message: msg}, nil
}

func main() {
	port := os.Getenv("GATEKEEPER_PORT")
	if port == "" {
		port = "50051"
	}

	portInt, err := strconv.Atoi(port)
	if err != nil {
		slog.Error("invalid GATEKEEPER_PORT", "port", port)
		os.Exit(1)
	}

	metricsPort := os.Getenv("GATEKEEPER_METRICS_PORT")
	if metricsPort == "" {
		metricsPort = strconv.Itoa(portInt + 1000)
	}

	allowedTokens := []string{
		"secret-token-alpha",
		"secret-token-beta",
	}

	policy := gate.NewPolicy(allowedTokens)
	grpcServer := grpc.NewServer()
	pb.RegisterGateServiceServer(grpcServer, &server{
		policy:  policy,
		metrics: newSrvMetrics(),
	})

	go func() {
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.Handler())
		slog.Info("backend metrics server starting", "port", metricsPort)
		if err := http.ListenAndServe(":"+metricsPort, mux); err != nil {
			slog.Error("metrics server failed", "err", err)
		}
	}()

	lis, err := net.Listen("tcp", ":"+port)
	if err != nil {
		slog.Error("failed to listen", "err", err)
		os.Exit(1)
	}

	slog.Info("GateKeeper server starting",
		"port", port,
		"metrics_port", metricsPort,
		"allowed_tokens", len(allowedTokens),
	)
	if err := grpcServer.Serve(lis); err != nil {
		slog.Error("serve failed", "err", err)
		os.Exit(1)
	}
}
