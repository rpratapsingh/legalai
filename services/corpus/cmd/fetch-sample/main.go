// Command fetch-sample downloads a small, repeatable set of public Supreme Court
// judgments from the AWS open dataset (CC-BY-4.0, maintained by Dattam Labs).
package main

import (
	"context"
	"encoding/json"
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

var client = &http.Client{Timeout: 10 * time.Minute}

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

type object struct {
	key  string
	size int64
	year int
}

func english(ctx context.Context, year int, maxBytes int64) (found []object, err error) {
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
			if strings.HasSuffix(o.Key, "_EN.pdf") && o.Size > 0 && o.Size <= maxBytes {
				found = append(found, object{o.Key, o.Size, year})
			}
		}
		if token = l.Next; token == "" {
			return found, nil
		}
	}
}

// keep holds one copy of each judgment. The dataset lists thousands of them under
// two years, and at least one of those copies is a web page saved by mistake, so
// the larger copy wins.
func keep(want map[string]object, o object) {
	name := strings.TrimSuffix(path.Base(o.key), "_EN.pdf")
	if have, ok := want[name]; !ok || o.size > have.size {
		want[name] = o
	}
}

// save writes to a temporary name first, so a stopped download never looks
// complete. A file already here is fetched again unless it has the listed size.
// Size 0 means the size is not known, and then the file must be JSON.
func save(ctx context.Context, o object, dst string) (n int64, err error) {
	if st, err := os.Stat(dst); err == nil && whole(dst, st.Size(), o.size) {
		return st.Size(), nil
	}
	for range 3 { // a connection can also break halfway through a file
		if n, err = saveOnce(ctx, o, dst); err == nil || ctx.Err() != nil {
			break
		}
	}
	return n, err
}

func whole(file string, have, want int64) bool {
	if want > 0 {
		return have == want
	}
	raw, err := os.ReadFile(file)
	return err == nil && json.Valid(raw)
}

func saveOnce(ctx context.Context, o object, dst string) (int64, error) {
	res, err := get(ctx, host+(&url.URL{Path: o.key}).EscapedPath())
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
	if !whole(dst+".part", n, o.size) {
		return 0, errors.Join(fmt.Errorf("%s: what arrived is not the file", o.key), os.Remove(dst+".part"))
	}
	return n, os.Rename(dst+".part", dst)
}

func main() {
	out := flag.String("out", "data/sc-sample", "folder to fill")
	perYear := flag.Int("per-year", 20, "judgments for each year")
	from, to := flag.Int("from", 1975, "first year"), flag.Int("to", 2024, "last year")
	maxMB := flag.Int64("max-mb", 5, "skip larger files")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail(err)
	}
	var files, bytes, noMeta atomic.Int64
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(8)
	want := map[string]object{}
	for year := *from; year <= *to; year++ {
		found, err := english(ctx, year, *maxMB<<20)
		if err != nil {
			fail(err)
		}
		// Spread across the year, always picking the same files.
		n := min(*perYear, len(found))
		for i := range n {
			keep(want, found[i*len(found)/n])
		}
	}
	for name, o := range want {
		g.Go(func() error {
			size, err := save(ctx, o, filepath.Join(*out, name+".pdf"))
			if err != nil {
				return err
			}
			files.Add(1)
			bytes.Add(size)
			if _, err := save(ctx, object{key: fmt.Sprintf("metadata/json/year=%d/%s.json", o.year, name)}, filepath.Join(*out, name+".json")); err != nil {
				if ctx.Err() != nil {
					return err
				}
				noMeta.Add(1)
			}
			return nil
		})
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
