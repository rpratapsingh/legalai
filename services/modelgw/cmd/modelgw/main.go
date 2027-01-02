// Command modelgw is the single way to reach any model.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/services/modelgw/internal/meter"
	"legalai.local/legalai/services/modelgw/internal/modelcalls"
	"legalai.local/legalai/services/modelgw/internal/provider"
	"legalai.local/legalai/services/modelgw/internal/routes"
	"legalai.local/legalai/services/modelgw/internal/server"
	"legalai.local/legalai/services/modelgw/migrations"
)

func main() {
	defer telemetry.Start(context.Background(), "modelgw")()
	do := run
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		do = migrate
	}
	if err := do(); err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

func migrate() error {
	db, err := sql.Open("pgx", os.Getenv("DB_MIGRATE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("modelgw.migrations"), goose.WithAllowOutofOrder(true))
	if err != nil {
		return err
	}
	_, err = p.Up(context.Background())
	return err
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	profile := os.Getenv("MODEL_PROFILE")
	table, err := routes.Load(fmt.Sprintf("config/models.%s.yaml", profile))
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", os.Getenv("MODELGW_ADDR"))
	if err != nil {
		return err
	}
	providers := map[string]provider.Provider{"fake": provider.Fake{}, "ollama": provider.Ollama{URL: os.Getenv("OLLAMA_URL"), HTTP: &http.Client{}}}
	if table.Defaults.Provider == "bedrock" {
		// The pod's own AWS role signs each call. There is no key to keep.
		aws, err := config.LoadDefaultConfig(ctx, config.WithRegion(table.Defaults.Region))
		if err != nil {
			return err
		}
		providers["bedrock"] = provider.NewBedrock(aws)
	}
	if profile == "claude-trial" {
		if os.Getenv("LEGALAI_ENV") != "local" {
			return errors.New("the Claude trial runs on a developer's computer only")
		}
		folder, more := "data/claude-trial", []option.RequestOption(nil)
		if standin := os.Getenv("CLAUDE_STANDIN"); standin != "" { // to try the set-up without Claude, with a folder of its own
			if !strings.HasPrefix(standin, "http://127.0.0.1:") {
				return errors.New("a stand-in for Claude must run on this computer")
			}
			folder, more = "data/claude-standin", append(more, option.WithBaseURL(standin))
		}
		trial, err := provider.NewTrial(folder, table.Defaults.MostDollars, time.Now(), more...)
		if err != nil {
			return err
		}
		if err := trial.Ready(ctx, table); err != nil {
			return err
		}
		providers["claude-trial"] = trial
	}
	g := rpc.NewServer(grpc.MaxRecvMsgSize(8 << 20))
	core, err := rpc.Dial(os.Getenv("CORE_USAGE_ADDR"))
	if err != nil {
		return err
	}
	defer core.Close()
	// Every model call for a matter is recorded. Without the database nothing runs,
	// so a call can never be made that cannot be shown later.
	write, err := pgxpool.New(ctx, os.Getenv("MODELGW_DB_WRITE_URL"))
	if err != nil {
		return err
	}
	defer write.Close()
	read, err := firmdb.Open(ctx, os.Getenv("MODELGW_DB_WRITE_URL"), os.Getenv("MODELGW_DB_READ_URL"))
	if err != nil {
		return err
	}
	defer read.Close()
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SCOPE_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("SCOPE_PUBLIC_KEY is not a public key")
	}
	store := &modelcalls.Store{Write: write, Read: read}
	s := server.New(table, providers)
	s.Meter = meter.New(corepb.NewUsageServiceClient(core))
	defer s.Meter.Close()
	s.Records = store
	pb.RegisterModelGatewayServiceServer(g, s)
	kept := &modelcalls.Server{Store: store, Key: ed25519.PublicKey(key), Routes: table}
	pb.RegisterRecordServiceServer(g, kept)
	pb.RegisterRecordEraseServiceServer(g, kept)
	go func() { <-ctx.Done(); g.GracefulStop() }()
	health.Ready(ctx)
	slog.Info("ready", "profile", profile, "jobs", len(table.Routes))
	return g.Serve(listener)
}
