// Command corpus loads public law.
// Usage: corpus serve | corpus migrate | corpus load <metadata folder> <text folder> | corpus index [-most-cited n]
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/health"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/services/corpus/internal/codes"
	"legalai.local/legalai/services/corpus/internal/library"
	"legalai.local/legalai/services/corpus/internal/review"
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
	case len(args) >= 1 && args[0] == "index":
		flags := flag.NewFlagSet("index", flag.ContinueOnError)
		most := flags.Int("most-cited", 0, "only this many judgments, the most cited first; 0 means all")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		conn, err := rpc.Dial(os.Getenv("MODELGW_ADDR"))
		if err != nil {
			return err
		}
		defer conn.Close()
		return withLibrary(ctx, func(l *library.Library) error {
			began, said := time.Now(), time.Now()
			return l.Fill(ctx, pb.NewModelGatewayServiceClient(conn), *most, func(p library.Progress) {
				if p.Done < p.Judgments && time.Since(said) < 30*time.Second {
					return
				}
				said = time.Now()
				took := time.Since(began)
				left := time.Duration(float64(took) / float64(p.Passages) * float64(p.Of-p.Passages))
				fmt.Printf("%d of %d judgments, %d of %d passages, %.0f a minute, about %s left\n", p.Done, p.Judgments, p.Passages, p.Of, float64(p.Passages)/took.Minutes(), left.Round(time.Minute))
			})
		})
	case len(args) == 3 && args[0] == "load":
		return withLibrary(ctx, func(l *library.Library) error {
			began := time.Now()
			c, err := l.Load(ctx, args[1], args[2])
			if err != nil {
				return err
			}
			fmt.Printf("%d judgments (%d held back), %d skipped without case details, %d passages, %d references to other cases, %.0fs\n", c.Judgments, c.HeldBack, c.Skipped, c.Passages, c.References, time.Since(began).Seconds())
			return nil
		})
	case len(args) == 1 && args[0] == "check-treatment":
		return withLibrary(ctx, func(l *library.Library) error {
			began := time.Now()
			c, err := l.CheckTreatment(ctx)
			if err != nil {
				return err
			}
			fmt.Printf("read %d judgments, learned %d other citations, found %d treatments; %d judgments have a negative one, %.0fs\n", c.Judgments, c.Aliases, c.Treatments, c.Negative, time.Since(began).Seconds())
			return nil
		})
	case len(args) == 1 && args[0] == "score-treatment":
		raw, err := os.ReadFile("evals/treatment.yaml")
		if err != nil {
			return err
		}
		var known library.KnownTreatment
		if err := yaml.UnmarshalWithOptions(raw, &known, yaml.Strict()); err != nil {
			return err
		}
		return withLibrary(ctx, func(l *library.Library) error {
			s, err := l.ScoreTreatment(ctx, known, os.Stdout)
			fmt.Printf("\n%d known, %d not in the library. Of the rest, %d marked and %d with the right later judgment. False alarms: %d\n", s.Known, s.Missing, s.Marked, s.RightCourt, s.FalseAlarms)
			return err
		})
	case len(args) == 2 && args[0] == "load-codes":
		pairs, err := codes.Read(args[1])
		if err != nil {
			return err
		}
		return withLibrary(ctx, func(l *library.Library) error {
			c, err := l.LoadCodes(ctx, pairs)
			if err != nil {
				return err
			}
			fmt.Printf("%d codes, %d sections, %d rows; %d rows still wait for a lawyer\n", c.Codes, c.Sections, c.Rows, c.Open)
			return nil
		})
	case len(args) == 1 && args[0] == "review-codes":
		return withLibrary(ctx, func(l *library.Library) error {
			found, err := l.WaitingCodes(ctx, 20)
			for _, x := range found {
				fmt.Printf("%s\n  %s (%s): %s\n", x.ID, x.Where, x.Kind, x.Topic)
				for _, line := range []string{x.Note, x.OldSource, x.OldEdition, x.NewSource} {
					if line != "" {
						fmt.Println("  " + line)
					}
				}
				fmt.Println()
			}
			return err
		})
	case len(args) == 4 && args[0] == "review-codes" && (args[2] == "confirm" || args[2] == "reject"):
		which, err := uuid.Parse(args[1])
		if err != nil {
			return err
		}
		return withLibrary(ctx, func(l *library.Library) error { return l.ReviewCode(ctx, which, args[2] == "confirm", args[3]) })
	case len(args) == 1 && args[0] == "score-codes":
		raw, err := os.ReadFile("evals/codes.yaml")
		if err != nil {
			return err
		}
		var known library.KnownCodes
		if err := yaml.UnmarshalWithOptions(raw, &known, yaml.Strict()); err != nil {
			return err
		}
		return withLibrary(ctx, func(l *library.Library) error {
			s, err := l.ScoreCodes(ctx, known, os.Stdout)
			if err != nil {
				return err
			}
			fmt.Printf("%d of %d known pairs are right. Test set checked by a lawyer: %t\n", s.Right, s.Known, known.Reviewed)
			if s.Right < s.Known {
				return errors.New("the mapping does not match the test set")
			}
			return nil
		})
	}
	return errors.New("usage: corpus serve | corpus migrate | corpus load <metadata folder> <text folder> | corpus index [-most-cited n] | corpus check-treatment | corpus score-treatment | corpus load-codes <folder> | corpus review-codes [<id> confirm|reject <your name>] | corpus score-codes")
}

func withLibrary(ctx context.Context, do func(*library.Library) error) error {
	db, err := pgxpool.New(ctx, os.Getenv("CORPUS_DB_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	return do(&library.Library{DB: db, Search: osearch.New(os.Getenv("OPENSEARCH_URL")), Index: os.Getenv("LAW_INDEX")})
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
	if err := health.Reach(ctx, "the search index", law.EnsureIndex); err != nil {
		return err
	}
	cpb.RegisterCorpusServiceServer(g, &library.Server{Models: pb.NewModelGatewayServiceClient(conn), Library: law})
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SCOPE_PUBLIC_KEY"))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("SCOPE_PUBLIC_KEY is missing; get it from `core public-key`")
	}
	// Only the review pages are reached from outside, and only by a reviewer.
	web := &http.Server{Addr: os.Getenv("CORPUS_HTTP_ADDR"), Handler: review.New(law, key), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	errs := make(chan error, 2)
	go func() { errs <- web.ListenAndServe() }()
	go func() { errs <- g.Serve(l) }()
	health.Ready(ctx)
	fmt.Println("corpus ready on", l.Addr())
	select {
	case err = <-errs:
	case <-ctx.Done():
		err = nil
	}
	bye, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = web.Shutdown(bye)
	g.GracefulStop()
	return err
}
