// Command load sends more and more requests through the real gateway and says how
// fast they were. It is for a test environment with invented matters only.
//
//	REQUESTS_PER_MINUTE=0 make dev     in one window, so nobody is slowed down
//	make load                          in another, with nothing else running
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type result struct {
	what string
	took time.Duration
	code int
}

func main() {
	base := flag.String("url", "http://127.0.0.1:8080", "a test environment, never one with clients")
	each := flag.Duration("for", 15*time.Second, "how long each level lasts")
	flag.Parse()
	if u, err := url.Parse(*base); err != nil || u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && !strings.HasSuffix(u.Hostname(), ".envoy-gateway-system") {
		fmt.Fprintln(os.Stderr, "only for this computer or the test cluster")
		os.Exit(2)
	}
	if err := run(*base, *each); err != nil {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(1)
	}
}

func run(base string, each time.Duration) error {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 512, MaxConnsPerHost: 512}}
	if err := signIn(c, base); err != nil {
		return err
	}
	matter, err := prepare(c, base)
	if err != nil {
		return err
	}
	// What the app asks for when a lawyer opens it, a matter, and its tabs.
	paths := map[string]string{
		"who am I": "/api/core/v1/me", "list of matters": "/api/core/v1/projects", "one matter": "/api/core/v1/projects/" + matter, "its files": "/api/core/v1/projects/" + matter + "/documents",
		"its threads": "/api/research/v1/projects/" + matter + "/threads", "its tables": "/api/agents/v1/projects/" + matter + "/tables", "its log": "/api/core/v1/projects/" + matter + "/log",
	}
	names := make([]string, 0, len(paths))
	for n := range paths {
		names = append(names, n)
	}
	slices.Sort(names)
	fmt.Printf("%-18s %9s %9s %9s %9s %8s\n", "at the same time", "a second", "half", "19 of 20", "slowest", "failed")
	for _, people := range []int{1, 10, 25, 50, 100, 200} {
		all := level(c, base, paths, names, people, each)
		line(fmt.Sprint(people), all, each)
		if people == 50 {
			for _, n := range names {
				line("  "+n, slices.DeleteFunc(slices.Clone(all), func(r result) bool { return r.what != n }), each)
			}
		}
	}
	return nil
}

func level(c *http.Client, base string, paths map[string]string, names []string, people int, each time.Duration) (all []result) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	end := time.Now().Add(each)
	for p := range people {
		wg.Go(func() {
			var mine []result
			for i := p; time.Now().Before(end); i++ {
				n := names[i%len(names)]
				began := time.Now()
				code := 0
				if r, err := c.Get(base + paths[n]); err == nil {
					_, _ = io.Copy(io.Discard, r.Body)
					r.Body.Close()
					code = r.StatusCode
				}
				mine = append(mine, result{n, time.Since(began), code})
			}
			mu.Lock()
			all = append(all, mine...)
			mu.Unlock()
		})
	}
	wg.Wait()
	return all
}

func line(name string, all []result, each time.Duration) {
	if len(all) == 0 {
		return
	}
	failed := 0
	for _, r := range all {
		if r.code != http.StatusOK {
			failed++
		}
	}
	slices.SortFunc(all, func(a, b result) int { return int(a.took - b.took) })
	at := func(share float64) string {
		return all[min(len(all)-1, int(share*float64(len(all))))].took.Round(100 * time.Microsecond).String()
	}
	fmt.Printf("%-18s %9.0f %9s %9s %9s %8d\n", name, float64(len(all))/each.Seconds(), at(.5), at(.95), at(1), failed)
}

var action = regexp.MustCompile(`<form[^>]*action="([^"]+)"`)

// signIn uses the sample person of the local login server.
func signIn(c *http.Client, base string) error {
	r, err := c.Get(base + "/api/core/v1/auth/login")
	if err != nil {
		return err
	}
	page, _ := io.ReadAll(r.Body)
	r.Body.Close()
	m := action.FindSubmatch(page)
	if m == nil {
		return fmt.Errorf("the login page has no form")
	}
	to, err := r.Request.URL.Parse(html.UnescapeString(string(m[1])))
	if err != nil {
		return err
	}
	if r, err = c.PostForm(to.String(), url.Values{"login": {"asha@example.test"}, "password": {"local-only"}}); err != nil {
		return err
	}
	r.Body.Close()
	if r, err = c.Get(base + "/api/core/v1/me"); err != nil {
		return err
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("sign-in failed (%d)", r.StatusCode)
	}
	return nil
}

func prepare(c *http.Client, base string) (string, error) {
	post := func(path string, body any) (id string, err error) {
		raw, _ := json.Marshal(body)
		r, err := c.Post(base+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			return "", err
		}
		defer r.Body.Close()
		var out struct{ ID string }
		if err := json.NewDecoder(r.Body).Decode(&out); err != nil || out.ID == "" {
			return "", fmt.Errorf("%s answered %d", path, r.StatusCode)
		}
		return out.ID, nil
	}
	client, err := post("/api/core/v1/clients", map[string]string{"name": "Load Test Client"})
	if err != nil {
		return "", err
	}
	return post("/api/core/v1/projects", map[string]string{"clientId": client, "name": "Load test", "kind": "contract"})
}
