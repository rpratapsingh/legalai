// Command outbound asks the few outside sources that our settings name. It is the
// only service that may reach the internet, and it holds no data.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	pb "legalai.local/legalai/contracts/gen/go/outboundv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/services/outbound/internal/microsoft"
	"legalai.local/legalai/services/outbound/internal/sources"
)

func main() {
	defer telemetry.Start(context.Background(), "outbound")()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SCOPE_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("SCOPE_PUBLIC_KEY is missing; get it from `core public-key`")
	}
	server, err := sources.New(os.Getenv("OUTBOUND_SOURCES"), os.Getenv("INDIAN_KANOON_TOKEN"), os.Getenv("LEGALAI_ENV") == "local")
	if err != nil {
		return err
	}
	at, err := net.Listen("tcp", os.Getenv("OUTBOUND_ADDR"))
	if err != nil {
		return err
	}
	g := rpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPC(key)))
	pb.RegisterOutboundServiceServer(g, server)
	pb.RegisterMicrosoftServiceServer(g, microsoft.New(os.Getenv("MICROSOFT_CLIENT_ID"), os.Getenv("MICROSOFT_STANDIN"), os.Getenv("LEGALAI_ENV") == "local"))
	errs := make(chan error, 1)
	go func() { errs <- g.Serve(at) }()
	health.Ready(ctx)
	slog.Info("ready")
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		g.GracefulStop()
		return nil
	}
}
