// Command core runs sign-in, clients, matters and permissions.
// `core public-key` prints the key other services check identities with.
// `core migrate` updates the database; `core seed-local` adds sample people.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"flag"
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
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"go.temporal.io/sdk/client"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	ingestpb "legalai.local/legalai/contracts/gen/go/ingestv1"
	outboundpb "legalai.local/legalai/contracts/gen/go/outboundv1"
	searchpb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/services/core/internal/api"
	"legalai.local/legalai/services/core/internal/filejobs"
	"legalai.local/legalai/services/core/internal/jobs"
	"legalai.local/legalai/services/core/internal/microsoft"
	"legalai.local/legalai/services/core/internal/outside"
	"legalai.local/legalai/services/core/internal/preferences"
	"legalai.local/legalai/services/core/internal/scim"
	"legalai.local/legalai/services/core/internal/signin"
	"legalai.local/legalai/services/core/internal/work"
	"legalai.local/legalai/services/core/migrations"
)

func main() {
	defer telemetry.Start(context.Background(), "core")()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run := serve
	if len(os.Args) > 1 {
		run = map[string]func(context.Context) error{"migrate": migrate, "seed-local": seedLocal, "public-key": publicKey, "add-firm": addFirm, "firm-login": firmLogin, "firm-way": firmWay, "firm-password": firmPassword, "add-admin": addAdmin}[os.Args[1]]
	}
	if run == nil {
		fmt.Fprintln(os.Stderr, "usage: core [migrate|seed-local|public-key|add-firm|firm-login|firm-way|firm-password|add-admin]")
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
	db, err := firmdb.Open(ctx, env("DB_WRITE_URL"), os.Getenv("DB_READ_URL"))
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
	temporal, err := client.NewLazyClient(client.Options{HostPort: env("TEMPORAL_ADDR"), Logger: slog.Default(), ContextPropagators: temporalx.Propagators()})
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
	gate := &outside.Gate{DB: db, Files: searchpb.NewSearchServiceClient(search)}
	seal, err := microsoft.NewSealer(os.Getenv("MICROSOFT_TOKEN_KEY"))
	if err != nil {
		return err
	}
	if os.Getenv("MICROSOFT_CLIENT_ID") == "" {
		seal = nil // legalAI is not registered with Microsoft here, so nothing can be connected
	}
	sharepoint := &microsoft.Service{DB: db, Seal: seal, Files: store}
	if at := os.Getenv("OUTBOUND_ADDR"); at != "" { // without it nothing can leave
		outbound, err := rpc.Dial(at)
		if err != nil {
			return err
		}
		defer outbound.Close()
		gate.Outbound = outboundpb.NewOutboundServiceClient(outbound)
		sharepoint.Outbound = outboundpb.NewMicrosoftServiceClient(outbound)
	}
	perMinute, err := strconv.Atoi(env("REQUESTS_PER_MINUTE"))
	if err != nil || perMinute < 0 {
		return errors.New("REQUESTS_PER_MINUTE must be a number, 0 for no limit")
	}
	more, err := signin.Providers(os.Getenv("SIGNIN_PROVIDERS"))
	if err != nil {
		return err
	}
	var si *signin.Handler
	err = health.Reach(ctx, "the sign-in service", func(context.Context) error {
		// It keeps the context it is given, so it gets the one that lasts.
		si, err = signin.New(ctx, db, key, signin.Config{Main: signin.Provider{Issuer: env("OIDC_ISSUER"), ClientID: env("OIDC_CLIENT_ID"), ClientSecret: env("OIDC_CLIENT_SECRET"), PasswordPath: os.Getenv("OIDC_PASSWORD_PATH")}, More: more,
			RedirectURL: base + "/api/core/v1/auth/callback", HomeURL: env("HOME_URL"), SecureCookies: os.Getenv("LEGALAI_ENV") != "local", PerMinute: perMinute})
		return err
	})
	if err != nil {
		return err
	}
	var invites api.Invites
	if a, b := os.Getenv("COGNITO_PASSWORD_POOL"), os.Getenv("COGNITO_CODE_POOL"); a != "" && b != "" {
		invites = &signin.Invites{API: cognitoidentityprovider.NewFromConfig(awsConfig, func(o *cognitoidentityprovider.Options) { o.Region = env("S3_REGION") }), Password: a, Coded: b}
	}
	public := chi.NewRouter()
	public.Use(telemetry.HTTP)
	public.Use(http.NewCrossOriginProtection().Handler) // other websites cannot act for a signed-in person
	public.Get("/v1/auth/login", si.Login)
	public.Post("/v1/auth/login", si.Login)
	public.Get("/v1/auth/ways", si.Ways)
	public.Mount("/v1/scim/v2", scim.New(db, perMinute)) // a firm's directory, with a key of its own
	public.Get("/v1/auth/callback", si.Callback)
	public.Post("/v1/auth/logout", si.Logout)
	public.Get("/v1/auth/password", si.Password)
	public.Post("/v1/auth/password", si.Password)
	public.Post("/v1/auth/addin", si.StartAddin)
	public.Post("/v1/auth/addin/end", si.EndAddin)
	after, _ := time.ParseDuration(os.Getenv("BRIEF_AFTER")) // empty: the default
	starter := jobs.Starter{Temporal: temporal, BriefAfter: after}
	public.Mount("/", api.New(db, store, starter, searchpb.NewSearchServiceClient(search), ingestpb.NewUnlockServiceClient(ingest), ingestpb.NewWordServiceClient(ingest), invites, gate, sharepoint, key.Public().(ed25519.PublicKey)))
	internal := http.NewServeMux()
	internal.HandleFunc("/internal/session/", si.Check)

	// Each caller reaches only its own port, so a service that is broken into
	// cannot use another's powers: only ingest may have core sign for a file's
	// uploader, only modelgw may record usage, and only research logs what it
	// was asked through its own port.
	guard := grpc.UnaryInterceptor(work.Guard(key.Public().(ed25519.PublicKey)))
	forAgents, forIngest, forModels, forResearch := rpc.NewServer(guard), rpc.NewServer(guard), rpc.NewServer(guard), rpc.NewServer(guard)
	tasks := &work.Server{DB: db, Key: key, Word: ingestpb.NewWordServiceClient(ingest), Reader: starter}
	corepb.RegisterWorkServiceServer(forAgents, tasks)
	corepb.RegisterMatterServiceServer(forAgents, tasks)
	corepb.RegisterLibraryServiceServer(forAgents, &work.Library{DB: db})
	corepb.RegisterDecisionServiceServer(forAgents, &work.Decisions{DB: db})
	corepb.RegisterOutsideServiceServer(forAgents, &work.Outside{Gate: gate})
	activity := &work.Activity{DB: db}
	corepb.RegisterActivityServiceServer(forResearch, activity)
	corepb.RegisterActivityServiceServer(forAgents, &work.Readings{Activity: activity})
	liked := &preferences.Server{DB: db}
	corepb.RegisterPreferenceServiceServer(forAgents, liked)
	corepb.RegisterPreferenceServiceServer(forResearch, liked)
	corepb.RegisterFileJobServiceServer(forIngest, &filejobs.Server{DB: db, Key: key, Bring: sharepoint, Briefs: starter})
	corepb.RegisterDeletionServiceServer(forIngest, &work.Eraser{DB: db})
	corepb.RegisterUsageServiceServer(forModels, &work.Usage{DB: db})
	go work.WatchErasing(ctx, db)

	errs := make(chan error, 6)
	for addr, server := range map[string]*grpc.Server{env("CORE_GRPC_ADDR"): forAgents, env("CORE_FILES_ADDR"): forIngest, env("CORE_USAGE_ADDR"): forModels, env("CORE_ACTIVITY_ADDR"): forResearch} {
		at, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		defer server.GracefulStop()
		go func() { errs <- server.Serve(at) }()
	}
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
		INSERT INTO core.people (id, firm_id, email, is_admin) VALUES
		('11111111-1111-4111-8111-111111111111','00000000-0000-4000-8000-000000000001','asha@example.test',false),
		('22222222-2222-4222-8222-222222222222','00000000-0000-4000-8000-000000000001','bilal@example.test',false),
		('33333333-3333-4333-8333-333333333333','00000000-0000-4000-8000-000000000001','admin@example.test',true) ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	// A second firm with a login of its own, to test that the two never mix.
	if _, err = db.ExecContext(ctx, `INSERT INTO core.firms VALUES ('00000000-0000-4000-8000-000000000002','North Law Firm') ON CONFLICT DO NOTHING`); err == nil {
		_, err = db.ExecContext(ctx, `INSERT INTO core.people (id, firm_id, email, is_admin) VALUES
			('44444444-4444-4444-8444-444444444444','00000000-0000-4000-8000-000000000002','nina@north.test',true) ON CONFLICT DO NOTHING`)
	}
	if err == nil {
		_, err = db.ExecContext(ctx, `INSERT INTO core.firm_logins (domain, firm_id, provider) VALUES ('example.test','00000000-0000-4000-8000-000000000001','main'),('north.test','00000000-0000-4000-8000-000000000002','north') ON CONFLICT DO NOTHING`)
	}
	if err == nil { // for the stand-ins of Microsoft and Google that `make dev` starts
		_, err = db.ExecContext(ctx, `INSERT INTO core.firm_ways VALUES ('00000000-0000-4000-8000-000000000001','microsoft','aaaaaaaa-0000-4000-8000-000000000001'),('00000000-0000-4000-8000-000000000001','google','example.test') ON CONFLICT DO NOTHING`)
	}
	if err != nil {
		return err
	}
	// Asha and Bilal approve library items. The samples are suggested by one and approved by the other.
	if _, err := db.ExecContext(ctx, `UPDATE core.people SET is_library_approver=true WHERE id IN ('11111111-1111-4111-8111-111111111111','22222222-2222-4222-8222-222222222222')`); err != nil {
		return err
	}
	samples, err := api.LibrarySamples()
	if err != nil {
		return err
	}
	for _, s := range samples {
		if _, err := db.ExecContext(ctx, `WITH i AS (INSERT INTO core.library_items (id,firm_id,kind,owner_id) VALUES ($1,'00000000-0000-4000-8000-000000000001',$3,'11111111-1111-4111-8111-111111111111') ON CONFLICT DO NOTHING RETURNING id, firm_id, owner_id)
			INSERT INTO core.library_versions (id,firm_id,item_id,number,title,about,body,state,made_by,decided_by,decided_at,review_by)
			SELECT $2, i.firm_id, i.id, 1, $4, $5, $6, 'approved', i.owner_id, '22222222-2222-4222-8222-222222222222', now(), (now() + interval '1 year')::date FROM i`, s.Id, s.VersionId, string(s.Kind), s.Title, s.About, s.Body); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `UPDATE core.library_items SET live_version=$2 WHERE id=$1 AND live_version IS NULL`, s.Id, s.VersionId); err != nil {
			return err
		}
	}
	_, err = db.ExecContext(ctx, `WITH f AS (INSERT INTO core.firms VALUES ('00000000-0000-4000-8000-000000000009','legalAI law review') ON CONFLICT DO NOTHING)
		INSERT INTO core.people (id, firm_id, email, is_reviewer) VALUES ('99999999-9999-4999-8999-999999999999','00000000-0000-4000-8000-000000000009','reviewer@example.test',true) ON CONFLICT DO NOTHING`)
	return err
}

// The three commands below are for our own staff, who run them against one cell.

func asOwner(ctx context.Context, query string, args ...any) error {
	db, err := sql.Open("pgx", env("DB_MIGRATE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	done, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, err := done.RowsAffected(); err != nil || n != 1 {
		return errors.New("nothing was changed; check the firm's ID")
	}
	return nil
}

func options(names ...string) (map[string]*string, error) {
	f, out := flag.NewFlagSet("core", flag.ContinueOnError), map[string]*string{}
	for _, n := range names {
		out[n] = f.String(n, "", "")
	}
	if err := f.Parse(os.Args[2:]); err != nil {
		return nil, err
	}
	for _, n := range names {
		if *out[n] == "" {
			return nil, fmt.Errorf("give -%s", n)
		}
	}
	return out, nil
}

func addFirm(ctx context.Context) error {
	o, err := options("name")
	if err != nil {
		return err
	}
	id := uuid.New()
	if err := asOwner(ctx, `INSERT INTO core.firms (id, name) VALUES ($1,$2)`, id, *o["name"]); err != nil {
		return err
	}
	fmt.Println(id)
	return nil
}

// firmLogin says which login proves addresses of this domain. Check first that the
// domain really belongs to the firm: whoever runs that login can open its accounts.
func firmLogin(ctx context.Context) error {
	o, err := options("firm", "domain", "provider")
	if err != nil {
		return err
	}
	switch *o["provider"] {
	case signin.Code, signin.Microsoft, signin.Google:
		return errors.New("that is no firm's own login; see firm-way and firm-password")
	}
	return asOwner(ctx, `INSERT INTO core.firm_logins (firm_id, domain, provider) VALUES ($1,lower($2),$3)
		ON CONFLICT (domain) DO UPDATE SET provider=EXCLUDED.provider WHERE firm_logins.firm_id=EXCLUDED.firm_id`, *o["firm"], *o["domain"], *o["provider"])
}

// firmWay lets a firm's people use Microsoft or Google. The proof is the firm's own
// tenant ID, or its Workspace domain (gmail.com for private accounts at Google).
// Check that it belongs to the firm: whoever runs it can sign in as anyone there.
func firmWay(ctx context.Context) error {
	o, err := options("firm", "way", "proof")
	if err != nil {
		return err
	}
	return asOwner(ctx, `INSERT INTO core.firm_ways (firm_id, way, proof) VALUES ($1,$2,lower($3)) ON CONFLICT (firm_id, way, proof) DO UPDATE SET proof=EXCLUDED.proof`, *o["firm"], *o["way"], *o["proof"])
}

// firmPassword says whether a firm's people may use a password at all. It also
// turns the code off, which helps a firm whose admins have locked themselves out.
func firmPassword(ctx context.Context) error {
	o, err := options("firm", "allowed")
	if err != nil {
		return err
	}
	if *o["allowed"] != "yes" && *o["allowed"] != "no" {
		return errors.New("say -allowed yes or -allowed no")
	}
	return asOwner(ctx, `UPDATE core.firms SET password_login=$2, password_code=false WHERE id=$1`, *o["firm"], *o["allowed"] == "yes")
}

// addAdmin names a firm's first admin, or a new one when the last has left.
func addAdmin(ctx context.Context) error {
	o, err := options("firm", "email")
	if err != nil {
		return err
	}
	return asOwner(ctx, `WITH u AS (INSERT INTO core.people (id, firm_id, email, is_admin) VALUES (gen_random_uuid(),$1,lower($2),true)
			ON CONFLICT (email) DO UPDATE SET is_admin=true, active=true WHERE people.firm_id=EXCLUDED.firm_id AND NOT people.is_reviewer RETURNING firm_id, id)
		INSERT INTO core.activity (firm_id, person_id, action, detail) SELECT firm_id, id, 'person.added', jsonb_build_object('person', id, 'admin', true) FROM u`, *o["firm"], *o["email"])
}
