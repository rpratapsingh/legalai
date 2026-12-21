// Command search keeps and searches passages from firm documents.
// `search migrate` updates its tables; run it after `core migrate`.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"google.golang.org/grpc"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	pb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/services/search/internal/store"
	"legalai.local/legalai/services/search/migrations"
)

func main() {
	defer telemetry.Start(context.Background(), "search")()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run := serve
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		run = migrate
	}
	if err := run(ctx); err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

func migrate(ctx context.Context) error {
	db, err := sql.Open("pgx", os.Getenv("DB_MIGRATE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("search.migrations"), goose.WithAllowOutofOrder(true))
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}

func serve(ctx context.Context) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SCOPE_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("SCOPE_PUBLIC_KEY is missing; get it from `core public-key`")
	}
	db, err := tenantdb.Open(ctx, os.Getenv("SEARCH_DB_WRITE_URL"), os.Getenv("SEARCH_DB_READ_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	models, err := rpc.Dial(os.Getenv("MODELGW_ADDR"), usage.Dial()...)
	if err != nil {
		return err
	}
	defer models.Close()
	s := &store.Server{DB: db, Search: osearch.New(os.Getenv("OPENSEARCH_URL")), Models: mpb.NewModelGatewayServiceClient(models), Index: os.Getenv("FIRM_INDEX")}
	if err := health.Reach(ctx, "the search index", s.EnsureIndex); err != nil {
		return err
	}
	l, err := net.Listen("tcp", os.Getenv("SEARCH_ADDR"))
	if err != nil {
		return err
	}
	g := rpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPCExcept(key, pb.SearchEraseService_ServiceDesc.ServiceName)), grpc.MaxRecvMsgSize(16<<20))
	pb.RegisterSearchServiceServer(g, s)
	pb.RegisterSearchEraseServiceServer(g, &store.Eraser{DB: db, Search: s.Search, Index: s.Index})
	go func() { <-ctx.Done(); g.GracefulStop() }()
	health.Ready(ctx)
	slog.Info("ready")
	return g.Serve(l)
}
