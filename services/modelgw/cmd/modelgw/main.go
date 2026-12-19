// Command modelgw is the single way to reach any model.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/services/modelgw/internal/provider"
	"legalai.local/legalai/services/modelgw/internal/routes"
	"legalai.local/legalai/services/modelgw/internal/server"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "modelgw"))
	if err := run(); err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	profile := os.Getenv("MODEL_PROFILE")
	t, err := routes.Load(fmt.Sprintf("config/models.%s.yaml", profile))
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", os.Getenv("MODELGW_ADDR"))
	if err != nil {
		return err
	}
	g := rpc.NewServer(grpc.MaxRecvMsgSize(8 << 20))
	pb.RegisterModelGatewayServiceServer(g, server.New(t, map[string]provider.Provider{
		"fake": provider.Fake{}, "ollama": provider.Ollama{URL: os.Getenv("OLLAMA_URL"), HTTP: &http.Client{}},
	}))
	go func() { <-ctx.Done(); g.GracefulStop() }()
	health.Ready(ctx)
	slog.Info("ready", "profile", profile, "jobs", len(t.Routes))
	return g.Serve(l)
}
