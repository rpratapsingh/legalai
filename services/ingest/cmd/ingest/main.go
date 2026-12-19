// Command ingest runs the jobs that turn uploads into searchable passages.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	searchpb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/services/ingest/internal/reading"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "ingest"))
	if err := run(context.Background()); err != nil {
		slog.Error("stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SCOPE_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("SCOPE_PUBLIC_KEY is missing; get it from `core public-key`")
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
	core, err := dial("CORE_GRPC_ADDR")
	if err != nil {
		return err
	}
	defer core.Close()
	search, err := dial("SEARCH_ADDR")
	if err != nil {
		return err
	}
	defer search.Close()
	t, err := client.Dial(client.Options{HostPort: os.Getenv("TEMPORAL_ADDR"), Logger: slog.Default()})
	if err != nil {
		return err
	}
	defer t.Close()
	w := worker.New(t, reading.Queue, worker.Options{MaxConcurrentActivityExecutionSize: 4, WorkerStopTimeout: 20 * time.Second})
	w.RegisterWorkflowWithOptions(reading.ReadDocument, workflow.RegisterOptions{Name: reading.WorkflowName})
	w.RegisterActivity(&reading.Activities{Core: corepb.NewDocumentJobServiceClient(core), Search: searchpb.NewSearchServiceClient(search), Files: store, Public: key})
	health.Ready(ctx)
	slog.Info("ready")
	return w.Run(worker.InterruptCh())
}
