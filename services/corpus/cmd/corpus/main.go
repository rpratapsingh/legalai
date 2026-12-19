// Command corpus loads public law.
// Usage: corpus serve | corpus migrate | corpus load <metadata folder> <text folder> | corpus embed
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/services/corpus/internal/library"
	"legalai.local/legalai/services/corpus/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "corpus:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 1 && args[0] == "migrate":
		db, err := sql.Open("pgx", os.Getenv("DB_MIGRATE_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("corpus.migrations"))
		if err != nil {
			return err
		}
		_, err = p.Up(ctx)
		return err
	case len(args) == 1 && args[0] == "serve":
		return serve(ctx)
	case len(args) == 1 && args[0] == "embed":
		conn, err := rpc.Dial(os.Getenv("MODELGW_ADDR"))
		if err != nil {
			return err
		}
		defer conn.Close()
		db, err := pgxpool.New(ctx, os.Getenv("CORPUS_DB_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		l := &library.Library{DB: db, Search: osearch.New(os.Getenv("OPENSEARCH_URL")), Index: os.Getenv("LAW_INDEX")}
		began := time.Now()
		return l.Embed(ctx, pb.NewModelGatewayServiceClient(conn), func(done, left int) {
			if left == 0 || done/1000 != (done-32)/1000 {
				fmt.Printf("%d passages done, %d left, %.0fs\n", done, left, time.Since(began).Seconds())
			}
		})
	case len(args) == 3 && args[0] == "load":
		db, err := pgxpool.New(ctx, os.Getenv("CORPUS_DB_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		l := &library.Library{DB: db, Search: osearch.New(os.Getenv("OPENSEARCH_URL")), Index: os.Getenv("LAW_INDEX")}
		if err := l.EnsureIndex(ctx); err != nil {
			return err
		}
		began := time.Now()
		c, err := l.Load(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		fmt.Printf("%d judgments (%d held back), %d passages, %d references to other cases, %.0fs\n", c.Judgments, c.HeldBack, c.Passages, c.References, time.Since(began).Seconds())
		return nil
	}
	return errors.New("usage: corpus serve | corpus migrate | corpus load <metadata folder> <text folder> | corpus embed")
}

func serve(ctx context.Context) error {
	db, err := pgxpool.New(ctx, os.Getenv("CORPUS_DB_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := rpc.Dial(os.Getenv("MODELGW_ADDR"))
	if err != nil {
		return err
	}
	defer conn.Close()
	l, err := net.Listen("tcp", os.Getenv("CORPUS_ADDR"))
	if err != nil {
		return err
	}
	g := rpc.NewServer()
	law := &library.Library{DB: db, Search: osearch.New(os.Getenv("OPENSEARCH_URL")), Index: os.Getenv("LAW_INDEX")}
	// A new installation has no judgments yet. It should find nothing, not fail.
	if err := law.EnsureIndex(ctx); err != nil {
		return err
	}
	cpb.RegisterCorpusServiceServer(g, &library.Server{Models: pb.NewModelGatewayServiceClient(conn), Library: law})
	go func() { <-ctx.Done(); g.GracefulStop() }()
	health.Ready(ctx)
	fmt.Println("corpus ready on", l.Addr())
	return g.Serve(l)
}
