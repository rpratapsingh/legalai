// Command ask runs one question through the real answer engine, for developers.
// Public law only: it has no project and reads no firm data.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/services/research/internal/answer"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	dial := func(name string) *grpc.ClientConn {
		c, err := rpc.Dial(os.Getenv(name))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return c
	}
	sources, _ := strconv.Atoi(os.Getenv("ANSWER_SOURCES"))
	e := answer.Engine{Law: cpb.NewCorpusServiceClient(dial("CORPUS_ADDR")), Models: mpb.NewModelGatewayServiceClient(dial("MODELGW_ADDR")), Sources: sources}
	began := time.Now()
	at := func() string { return fmt.Sprintf("%5.1fs ", time.Since(began).Seconds()) }
	r, err := e.Run(ctx, answer.Question{Text: strings.Join(os.Args[1:], " ")}, answer.Out{
		Status: func(s string) error { fmt.Println(at() + s); return nil },
		Paragraph: func(text string, sources []answer.Source, _ string) error {
			fmt.Println(at() + text)
			for _, s := range sources {
				where := fmt.Sprintf("page %d", s.Page)
				if s.Paragraph > 0 {
					where = fmt.Sprintf("para %d", s.Paragraph)
				}
				fmt.Printf("         - %.70s, %s, %s\n", s.Title, strings.Join(s.Citations, " / "), where)
			}
			return nil
		},
	})
	if err != nil {
		fmt.Println(at()+"failed:", err)
		os.Exit(1)
	}
	fmt.Printf("%s%s, removed %v, keyword only: %v, bad reply: %v\n", at(), r.Outcome, r.Reasons, r.KeywordOnly, r.BadReply)
}
