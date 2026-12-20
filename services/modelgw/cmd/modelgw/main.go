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

	"github.com/aws/aws-sdk-go-v2/config"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/services/modelgw/internal/meter"
	"legalai.local/legalai/services/modelgw/internal/provider"
	"legalai.local/legalai/services/modelgw/internal/routes"
	"legalai.local/legalai/services/modelgw/internal/server"
)

func main() {
	defer telemetry.Start(context.Background(), "modelgw")()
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
	providers := map[string]provider.Provider{"fake": provider.Fake{}, "ollama": provider.Ollama{URL: os.Getenv("OLLAMA_URL"), HTTP: &http.Client{}}}
	if t.Defaults.Provider == "bedrock" {
		// The pod's own AWS role signs each call. There is no key to keep.
		aws, err := config.LoadDefaultConfig(ctx, config.WithRegion(t.Defaults.Region))
		if err != nil {
			return err
		}
		providers["bedrock"] = provider.NewBedrock(aws)
	}
	g := rpc.NewServer(grpc.MaxRecvMsgSize(8 << 20))
	core, err := rpc.Dial(os.Getenv("CORE_GRPC_ADDR"))
	if err != nil {
		return err
	}
	defer core.Close()
	s := server.New(t, providers)
	s.Meter = meter.New(corepb.NewUsageServiceClient(core))
	defer s.Meter.Close()
	pb.RegisterModelGatewayServiceServer(g, s)
	go func() { <-ctx.Done(); g.GracefulStop() }()
	health.Ready(ctx)
	slog.Info("ready", "profile", profile, "jobs", len(t.Routes))
	return g.Serve(l)
}
