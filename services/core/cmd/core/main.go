// Command core runs sign-in, clients, projects and permissions.
// `core public-key` prints the key other services check identities with.
// `core migrate` updates the database; `core seed-local` adds sample people.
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
	"strconv"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/go-chi/chi/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"go.temporal.io/sdk/client"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	ingestpb "legalai.local/legalai/contracts/gen/go/ingestv1"
	searchpb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/services/core/internal/api"
	"legalai.local/legalai/services/core/internal/documents"
	"legalai.local/legalai/services/core/internal/jobs"
	"legalai.local/legalai/services/core/internal/signin"
	"legalai.local/legalai/services/core/internal/work"
	"legalai.local/legalai/services/core/migrations"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "core"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run := serve
	if len(os.Args) > 1 {
		run = map[string]func(context.Context) error{"migrate": migrate, "seed-local": seedLocal, "public-key": publicKey}[os.Args[1]]
	}
	if run == nil {
		fmt.Fprintln(os.Stderr, "usage: core [migrate|seed-local|public-key]")
		os.Exit(2)
	}
	if err := run(ctx); err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

func env(name string) string {
	v := os.Getenv(name)
	if v == "" {
		slog.Error("missing setting", "name", name)
		os.Exit(1)
	}
	return v
}

func serve(ctx context.Context) error {
	key, err := signingKey()
	if err != nil {
		return err
	}
	db, err := tenantdb.Open(ctx, env("DB_WRITE_URL"), os.Getenv("DB_READ_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	base := env("PUBLIC_URL")
	awsConfig, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	store := files.New(awsConfig, files.Config{Endpoint: os.Getenv("S3_ENDPOINT"), Region: env("S3_REGION"), AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY"),
		Quarantine: env("S3_QUARANTINE_BUCKET"), Documents: env("S3_DOCUMENTS_BUCKET")})
	temporal, err := client.NewLazyClient(client.Options{HostPort: env("TEMPORAL_ADDR"), Logger: slog.Default()})
	if err != nil {
		return err
	}
	defer temporal.Close()
	search, err := rpc.Dial(env("SEARCH_ADDR"))
	if err != nil {
		return err
	}
	defer search.Close()
	ingest, err := rpc.Dial(env("INGEST_ADDR"))
	if err != nil {
		return err
	}
	defer ingest.Close()
	perMinute, err := strconv.Atoi(env("REQUESTS_PER_MINUTE"))
	if err != nil || perMinute < 0 {
		return errors.New("REQUESTS_PER_MINUTE must be a number, 0 for no limit")
	}
	var si *signin.Handler
	err = health.Reach(ctx, "the sign-in service", func(context.Context) error {
		// It keeps the context it is given, so it gets the one that lasts.
		si, err = signin.New(ctx, db, key, signin.Config{Issuer: env("OIDC_ISSUER"), ClientID: env("OIDC_CLIENT_ID"), ClientSecret: env("OIDC_CLIENT_SECRET"),
			RedirectURL: base + "/api/core/v1/auth/callback", HomeURL: env("HOME_URL"), SecureCookies: os.Getenv("LEGALAI_ENV") != "local", PerMinute: perMinute})
		return err
	})
	if err != nil {
		return err
	}
	public := chi.NewRouter()
	public.Use(http.NewCrossOriginProtection().Handler) // other websites cannot act for a signed-in person
	public.Get("/v1/auth/login", si.Login)
	public.Get("/v1/auth/callback", si.Callback)
	public.Post("/v1/auth/logout", si.Logout)
	public.Mount("/", api.New(db, store, jobs.Starter{Temporal: temporal}, searchpb.NewSearchServiceClient(search), ingestpb.NewUnlockServiceClient(ingest), key.Public().(ed25519.PublicKey)))
	internal := http.NewServeMux()
	internal.HandleFunc("/internal/session/", si.Check)

	jobsAt, err := net.Listen("tcp", env("CORE_GRPC_ADDR"))
	if err != nil {
		return err
	}
	background := rpc.NewServer(grpc.UnaryInterceptor(work.Guard(key.Public().(ed25519.PublicKey)))) // reachable only inside the cluster
	tasks := &work.Server{DB: db, Key: key}
	corepb.RegisterWorkServiceServer(background, tasks)
	corepb.RegisterProjectServiceServer(background, tasks)
	corepb.RegisterDeletionServiceServer(background, &work.Eraser{DB: db})
	corepb.RegisterUsageServiceServer(background, &work.Usage{DB: db})
	corepb.RegisterDocumentJobServiceServer(background, &documents.Server{DB: db, Key: key})
	defer background.GracefulStop()

	errs := make(chan error, 3)
	go func() { errs <- background.Serve(jobsAt) }()
	var servers []*http.Server
	for addr, h := range map[string]http.Handler{env("CORE_ADDR"): public, env("CORE_INTERNAL_ADDR"): internal} {
		s := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
		servers = append(servers, s)
		go func() { errs <- s.ListenAndServe() }()
	}
	health.Ready(ctx)
	slog.Info("ready")
	select {
	case err = <-errs:
	case <-ctx.Done():
		err = nil
	}
	bye, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(bye)
	}
	return err
}

func signingKey() (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(env("SCOPE_SIGNING_SEED"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("SCOPE_SIGNING_SEED must be 32 bytes in base64")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func publicKey(context.Context) error {
	key, err := signingKey()
	if err == nil {
		fmt.Println(base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
	}
	return err
}

func migrate(ctx context.Context) error {
	db, err := sql.Open("pgx", env("DB_MIGRATE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("core.migrations"), goose.WithAllowOutofOrder(true))
	if err != nil {
		return err
	}
	done, err := p.Up(ctx)
	slog.Info("migrated", "applied", len(done))
	return err
}

func seedLocal(ctx context.Context) error {
	if os.Getenv("LEGALAI_ENV") != "local" {
		return errors.New("sample people are for local use only")
	}
	db, err := sql.Open("pgx", env("DB_MIGRATE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `WITH f AS (INSERT INTO core.firms VALUES ('00000000-0000-4000-8000-000000000001','Sample Law Firm') ON CONFLICT DO NOTHING)
		INSERT INTO core.users (id, firm_id, email, is_admin) VALUES
		('11111111-1111-4111-8111-111111111111','00000000-0000-4000-8000-000000000001','asha@example.test',false),
		('22222222-2222-4222-8222-222222222222','00000000-0000-4000-8000-000000000001','bilal@example.test',false),
		('33333333-3333-4333-8333-333333333333','00000000-0000-4000-8000-000000000001','admin@example.test',true) ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `WITH f AS (INSERT INTO core.firms VALUES ('00000000-0000-4000-8000-000000000009','legalAI law review') ON CONFLICT DO NOTHING)
		INSERT INTO core.users (id, firm_id, email, is_reviewer) VALUES ('99999999-9999-4999-8999-999999999999','00000000-0000-4000-8000-000000000009','reviewer@example.test',true) ON CONFLICT DO NOTHING`)
	return err
}
