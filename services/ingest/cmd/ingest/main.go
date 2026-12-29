// Command ingest runs the jobs that turn uploads into searchable passages.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	ingestpb "legalai.local/legalai/contracts/gen/go/ingestv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	searchpb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/services/ingest/internal/child"
	"legalai.local/legalai/services/ingest/internal/erasing"
	"legalai.local/legalai/services/ingest/internal/parts"
	"legalai.local/legalai/services/ingest/internal/reading"
	"legalai.local/legalai/services/ingest/internal/scan"
	"legalai.local/legalai/services/ingest/internal/unlock"
	"legalai.local/legalai/services/ingest/internal/word"
)

func main() {
	if len(os.Args) > 1 {
		if one := map[string]func(io.Reader, io.Writer) int{unlock.ChildArg: unlock.One, word.ChildArg: word.One, parts.ChildArg: parts.One}[os.Args[1]]; one != nil {
			child.Limit()
			os.Exit(one(os.Stdin, os.Stdout))
		}
	}
	defer telemetry.Start(context.Background(), "ingest")()
	do := run
	if len(os.Args) > 1 && os.Args[1] == "erase-due" {
		do = eraseDue
	}
	if err := do(context.Background()); err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

// eraseDue looks now for what is due, without waiting for the hour. It erases
// nothing that the hourly look would not.
func eraseDue(ctx context.Context) error {
	t, err := temporalx.Connect(ctx, os.Getenv("TEMPORAL_ADDR"))
	if err != nil {
		return err
	}
	defer t.Close()
	return erasing.Now(ctx, t)
}

func run(ctx context.Context) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SCOPE_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("SCOPE_PUBLIC_KEY is missing; get it from `core public-key`")
	}
	scanner, err := scan.Choose(os.Getenv("SCANNING"), os.Getenv("SCANNER_ADDR"))
	if err != nil {
		return err
	}
	if _, off := scanner.(scan.Off); off {
		slog.Warn("malware scanning is OFF: uploads are opened without being checked; never run like this with real files")
	}
	base, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	store := files.New(base, files.Config{Endpoint: os.Getenv("S3_ENDPOINT"), Region: os.Getenv("S3_REGION"), AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY"),
		Quarantine: os.Getenv("S3_QUARANTINE_BUCKET"), Documents: os.Getenv("S3_DOCUMENTS_BUCKET")})
	dial := func(name string) (*grpc.ClientConn, error) {
		return rpc.Dial(os.Getenv(name))
	}
	core, err := dial("CORE_FILES_ADDR")
	if err != nil {
		return err
	}
	defer core.Close()
	search, err := rpc.Dial(os.Getenv("SEARCH_ADDR"), usage.DialWork()...) // its model calls say which file they read
	if err != nil {
		return err
	}
	defer search.Close()
	// Its calls say which file they read, so the record of each call names it.
	models, err := rpc.Dial(os.Getenv("MODELGW_ADDR"), usage.DialWork()...)
	if err != nil {
		return err
	}
	defer models.Close()
	t, err := temporalx.Connect(ctx, os.Getenv("TEMPORAL_ADDR"))
	if err != nil {
		return err
	}
	defer t.Close()
	w := worker.New(t, reading.Queue, worker.Options{MaxConcurrentActivityExecutionSize: 4, WorkerStopTimeout: 20 * time.Second, Interceptors: []interceptor.WorkerInterceptor{&temporalx.Measured{}}})
	w.RegisterWorkflowWithOptions(reading.ReadFile, workflow.RegisterOptions{Name: reading.WorkflowName})
	w.RegisterActivity(&reading.Activities{Models: mpb.NewModelGatewayServiceClient(models), Core: corepb.NewFileJobServiceClient(core), Search: searchpb.NewSearchServiceClient(search), Files: store, Scanner: scanner, Public: key})
	w.RegisterWorkflowWithOptions(erasing.EraseDue, workflow.RegisterOptions{Name: erasing.DueName})
	w.RegisterWorkflowWithOptions(erasing.Erase, workflow.RegisterOptions{Name: erasing.WorkflowName})
	w.RegisterActivityWithOptions(&erasing.Activities{Core: corepb.NewDeletionServiceClient(core), Search: searchpb.NewSearchEraseServiceClient(search), Files: store}, activity.RegisterOptions{Name: erasing.Prefix})
	if err := erasing.EveryHour(ctx, t); err != nil {
		return errors.New("the hourly look for what is due could not be set")
	}
	// For core only: it opens locked files, and reads and edits Word files. See
	// packages unlock and word.
	l, err := net.Listen("tcp", os.Getenv("INGEST_ADDR"))
	if err != nil {
		return err
	}
	g := rpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPC(key)))
	ingestpb.RegisterUnlockServiceServer(g, unlock.New(store))
	ingestpb.RegisterWordServiceServer(g, word.New(store))
	go func() {
		if err := g.Serve(l); err != nil {
			slog.Error("answering calls stopped", "error", err.Error())
			os.Exit(1)
		}
	}()
	defer g.GracefulStop()
	health.Ready(ctx)
	slog.Info("ready")
	return w.Run(worker.InterruptCh())
}
