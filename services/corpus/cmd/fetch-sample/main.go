// Command fetch-sample downloads a small, repeatable set of public Supreme Court
// judgments from the AWS open dataset (CC-BY-4.0, maintained by Dattam Labs).
package main

import (
	"context"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
)

const host = "https://indian-supreme-court-judgments.s3.ap-south-1.amazonaws.com/"

var client = &http.Client{Timeout: 2 * time.Minute}

type listing struct {
	Contents []struct {
		Key  string `xml:"Key"`
		Size int64  `xml:"Size"`
	} `xml:"Contents"`
	Next string `xml:"NextContinuationToken"`
}

func get(ctx context.Context, u string) (*http.Response, error) {
	var last error
	for try := range 4 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<try) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err == nil && res.StatusCode == http.StatusOK {
			return res, nil
		}
		if err == nil {
			res.Body.Close()
			err = fmt.Errorf("%s: %s", u, res.Status)
			if res.StatusCode == http.StatusNotFound {
				return nil, err
			}
		}
		last = err
	}
	return nil, last
}

func english(ctx context.Context, year int) (keys []string, err error) {
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {fmt.Sprintf("data/pdf/year=%d/english/", year)}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		res, err := get(ctx, host+"?"+q.Encode())
		if err != nil {
			return nil, err
		}
		var l listing
		err = xml.NewDecoder(res.Body).Decode(&l)
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, o := range l.Contents {
			if strings.HasSuffix(o.Key, "_EN.pdf") && o.Size > 0 && o.Size < 5<<20 {
				keys = append(keys, o.Key)
			}
		}
		if token = l.Next; token == "" {
			return keys, nil
		}
	}
}

// save writes to a temporary name first, so a stopped download never looks complete.
func save(ctx context.Context, key, dst string) (int64, error) {
	if st, err := os.Stat(dst); err == nil {
		return st.Size(), nil
	}
	res, err := get(ctx, host+(&url.URL{Path: key}).EscapedPath())
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	f, err := os.Create(dst + ".part")
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, res.Body)
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, err
	}
	return n, os.Rename(dst+".part", dst)
}

func main() {
	out := flag.String("out", "data/sc-sample", "folder to fill")
	perYear := flag.Int("per-year", 20, "judgments for each year")
	from, to := flag.Int("from", 1975, "first year"), flag.Int("to", 2024, "last year")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail(err)
	}
	var files, bytes, noMeta atomic.Int64
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(8)
	for year := *from; year <= *to; year++ {
		keys, err := english(ctx, year)
		if err != nil {
			fail(errors.Join(err, g.Wait()))
		}
		// Spread across the year, always picking the same files.
		n := min(*perYear, len(keys))
		for i := range n {
			key := keys[i*len(keys)/n]
			name := strings.TrimSuffix(path.Base(key), "_EN.pdf")
			g.Go(func() error {
				size, err := save(ctx, key, filepath.Join(*out, name+".pdf"))
				if err != nil {
					return err
				}
				files.Add(1)
				bytes.Add(size)
				if _, err := save(ctx, fmt.Sprintf("metadata/json/year=%d/%s.json", year, name), filepath.Join(*out, name+".json")); err != nil {
					if ctx.Err() != nil {
						return err
					}
					noMeta.Add(1)
				}
				return nil
			})
		}
	}
	if err := g.Wait(); err != nil {
		fail(err)
	}
	fmt.Printf("%d judgments, %d MB, %d without metadata\n", files.Load(), bytes.Load()>>20, noMeta.Load())
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fetch-sample:", err)
	os.Exit(1)
}
