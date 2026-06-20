package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "github.com/likhithy99/gatekeeper/gen/gatekeeperpb"
)

func check(client pb.GateServiceClient, token, resource string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := client.Check(ctx, &pb.CheckRequest{
		Token:    token,
		Resource: resource,
	})
	if err != nil {
		slog.Error("RPC failed", "err", err)
		return
	}

	status := "DENIED"
	if resp.Allowed {
		status = "ALLOWED"
	}
	fmt.Printf("[%s] token=%q resource=%q — %s\n", status, token, resource, resp.Message)
}

func main() {
	addr := os.Getenv("GATEKEEPER_ADDR")
	if addr == "" {
		addr = "localhost:50051"
	}

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		slog.Error("failed to connect", "addr", addr, "err", err)
		os.Exit(1)
	}
	defer conn.Close()

	client := pb.NewGateServiceClient(conn)

	slog.Info("connected to GateKeeper", "addr", addr)

	// Known-good token.
	check(client, "secret-token-alpha", "/api/data")
	// Unknown token — should be denied.
	check(client, "bad-token", "/api/data")
	// Second valid token, different resource.
	check(client, "secret-token-beta", "/admin/settings")
}
