// Command research answers questions inside matters.
// `research migrate` updates its tables; run it after `core migrate`.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"google.golang.org/grpc"

	apb "legalai.local/legalai/contracts/gen/go/agentsv1"
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	rpb "legalai.local/legalai/contracts/gen/go/researchv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/services/research/internal/answer"
	"legalai.local/legalai/services/research/internal/api"
	"legalai.local/legalai/services/research/internal/threads"
	"legalai.local/legalai/services/research/migrations"
)

func main() {
	defer telemetry.Start(context.Background(), "research")()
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
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("research.migrations"), goose.WithAllowOutofOrder(true))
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
	db, err := firmdb.Open(ctx, os.Getenv("RESEARCH_DB_WRITE_URL"), os.Getenv("RESEARCH_DB_READ_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	law, err := rpc.Dial(os.Getenv("CORPUS_ADDR"))
	if err != nil {
		return err
	}
	defer law.Close()
	models, err := rpc.Dial(os.Getenv("MODELGW_ADDR"), usage.Dial()...)
	if err != nil {
		return err
	}
	defer models.Close()
	search, err := rpc.Dial(os.Getenv("SEARCH_ADDR"), usage.DialWork()...)
	if err != nil {
		return err
	}
	defer search.Close()
	files := spb.NewSearchServiceClient(search)
	// core's door for research: the monthly limit and the log of what was asked.
	core, err := rpc.Dial(os.Getenv("CORE_ACTIVITY_ADDR"))
	if err != nil {
		return err
	}
	defer core.Close()
	// agents' door for research: the matter's case facts, and which files belong together.
	agents, err := rpc.Dial(os.Getenv("AGENTS_GRPC_ADDR"), rpc.Patient(apb.FactService_ServiceDesc.ServiceName, time.Minute))
	if err != nil {
		return err
	}
	defer agents.Close()
	sources, _ := strconv.Atoi(os.Getenv("ANSWER_SOURCES"))
	library := cpb.NewCorpusServiceClient(law)
	activity := corepb.NewActivityServiceClient(core)
	preferences := corepb.NewPreferenceServiceClient(core)
	t := threads.New(db, &answer.Engine{Law: library, Files: files, Models: mpb.NewModelGatewayServiceClient(models), Readings: activity, Facts: apb.NewFactServiceClient(agents), Relations: apb.NewRelationServiceClient(agents), Preferences: preferences, Sources: sources})
	t.Activity, t.Skills = activity, preferences
	s := &http.Server{Addr: os.Getenv("RESEARCH_ADDR"), Handler: api.New(t, library, files, mpb.NewRecordServiceClient(models), mpb.NewModelGatewayServiceClient(models), key), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	// For the agents service only. No route from outside leads here.
	l, err := net.Listen("tcp", os.Getenv("RESEARCH_GRPC_ADDR"))
	if err != nil {
		return err
	}
	g := rpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPCExcept(key, rpb.ThreadEraseService_ServiceDesc.ServiceName)))
	rpb.RegisterThreadServiceServer(g, &threads.Server{Threads: t})
	rpb.RegisterThreadEraseServiceServer(g, &threads.Eraser{DB: db, Files: spb.NewSearchEraseServiceClient(search)})
	defer g.GracefulStop()
	errs := make(chan error, 2)
	go func() { errs <- s.ListenAndServe() }()
	go func() { errs <- g.Serve(l) }()
	health.Ready(ctx)
	slog.Info("ready")
	select {
	case err = <-errs:
	case <-ctx.Done():
		err = nil
	}
	bye, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_ = s.Shutdown(bye)
	t.Close(bye)
	return err
}
