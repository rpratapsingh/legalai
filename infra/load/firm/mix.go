package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/rpc"
)

type result struct {
	what string
	took time.Duration
	code int
	who  string // for a read that failed: whose, and of which matter
	of   string
}

// person is one invented lawyer with a session of their own and the matters they can open.
type person struct {
	id, cookie string
	admin      bool
	matters    []string // the first is one they own, when they own one
}

type load struct {
	base  string
	each  time.Duration
	c     *http.Client
	db    *pgx.Conn
	firm  string
	crowd []person
}

func mix(ctx context.Context) error {
	flags := flag.NewFlagSet("run", flag.ExitOnError)
	base := flags.String("url", "http://127.0.0.1:8080", "the gateway on this computer")
	each := flags.Duration("for", 15*time.Second, "how long each level lasts")
	which := flags.String("mix", "reading", "reading, working or admin")
	_ = flags.Parse(os.Args[2:])
	if u, err := url.Parse(*base); err != nil || u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" {
		return errors.New("only the gateway on this computer")
	}
	db, err := loadDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	l := &load{base: *base, each: *each, db: db,
		c: &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 512, MaxConnsPerHost: 512}}}
	if err := l.people(ctx, 200); err != nil {
		return err
	}
	defer l.signOut(context.WithoutCancel(ctx))
	// The app must be serving this database, or every answer would be "not found".
	if _, code := l.get(l.crowd[1], "/api/core/v1/me"); code != http.StatusOK {
		return fmt.Errorf("the gateway answered %d for an invented person; is LOAD_DB=legalai_load make dev running?", code)
	}
	if _, err := db.Exec(ctx, `SELECT pg_stat_statements_reset()`); err != nil {
		return fmt.Errorf("query statistics are off (%w); compose.yaml turns them on", err)
	}
	switch *which {
	case "reading":
		return l.reading()
	case "working":
		return l.working(ctx)
	case "admin":
		return l.adminChanges(ctx)
	}
	return fmt.Errorf("no mix called %q", *which)
}

// people gives n invented lawyers, the first admin first, a session each.
func (l *load) people(ctx context.Context, n int) error {
	if err := l.db.QueryRow(ctx, `SELECT id::text FROM core.firms WHERE name = 'Load Test Firm'`).Scan(&l.firm); err != nil {
		return errors.New("the load firm is missing; make load-firm makes it")
	}
	rows, err := l.db.Query(ctx, `
		SELECT p.id::text, p.is_admin, coalesce(array_agg(a.matter_id::text ORDER BY a.role = 'owner' DESC, a.matter_id) FILTER (WHERE a.matter_id IS NOT NULL), '{}')
		FROM core.people p LEFT JOIN core.matter_access a ON a.firm_id = p.firm_id AND a.person_id = p.id
		WHERE p.firm_id = $1 AND (p.email = 'p0001@load.test' OR NOT p.is_admin)
		GROUP BY p.id, p.is_admin, p.email ORDER BY p.is_admin DESC, p.email`, l.firm)
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (p person, err error) { return p, r.Scan(&p.id, &p.admin, &p.matters) })
	if err != nil {
		return err
	}
	// The admin, then every fifth person with a matter, so juniors and partners both come.
	for i, p := range all {
		if p.admin || i%5 == 0 && len(p.matters) > 0 {
			l.crowd = append(l.crowd, p)
		}
		if len(l.crowd) == n {
			break
		}
	}
	batch := &pgx.Batch{}
	for i := range l.crowd {
		raw := make([]byte, 32)
		_, _ = rand.Read(raw)
		l.crowd[i].cookie = hex.EncodeToString(raw)
		sum := sha256.Sum256([]byte(l.crowd[i].cookie))
		batch.Queue(`INSERT INTO core.sessions (token_hash, firm_id, person_id) VALUES ($1, $2, $3)`, sum[:], l.firm, l.crowd[i].id)
	}
	return l.db.SendBatch(ctx, batch).Close()
}

func (l *load) signOut(ctx context.Context) {
	for _, p := range l.crowd {
		sum := sha256.Sum256([]byte(p.cookie))
		_, _ = l.db.Exec(ctx, `DELETE FROM core.sessions WHERE token_hash = $1`, sum[:])
	}
}

func (l *load) do(p person, method, path string, body any) (*http.Response, int) {
	var in io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		in = bytes.NewReader(raw)
	}
	r, _ := http.NewRequest(method, l.base+path, in)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: "legalai_session", Value: p.cookie})
	w, err := l.c.Do(r)
	if err != nil {
		return nil, 0
	}
	return w, w.StatusCode
}

func (l *load) get(p person, path string) ([]byte, int) {
	w, code := l.do(p, http.MethodGet, path, nil)
	if w == nil {
		return nil, code
	}
	defer w.Body.Close()
	b, _ := io.ReadAll(w.Body)
	return b, code
}

// post sends a change, keeps the answer in out, and calls every 2xx a 200.
func (l *load) post(p person, method, path string, body, out any) int {
	w, code := l.do(p, method, path, body)
	if w == nil {
		return code
	}
	defer w.Body.Close()
	if out != nil {
		_ = json.NewDecoder(w.Body).Decode(out)
	}
	if code >= 200 && code < 300 {
		return http.StatusOK
	}
	return code
}

// timed runs one request and keeps how long it took.
func timed(what string, call func() int) result {
	began := time.Now()
	code := call()
	return result{what: what, took: time.Since(began), code: code}
}

// reads are what a lawyer's screens ask for. The admin reads the firm's log and usage.
func (l *load) reads(p person, i int) (what, path, matter string) {
	if p.admin {
		all := [][2]string{{"firm activity", "/api/core/v1/activity"}, {"usage", "/api/core/v1/usage"}, {"list of matters", "/api/core/v1/matters"}}
		return all[i%len(all)][0], all[i%len(all)][1], ""
	}
	m := p.matters[i%len(p.matters)]
	all := [][2]string{
		{"who am I", "/api/core/v1/me"}, {"list of matters", "/api/core/v1/matters"}, {"one matter", "/api/core/v1/matters/" + m},
		{"its files", "/api/core/v1/matters/" + m + "/files"}, {"its threads", "/api/research/v1/matters/" + m + "/threads"},
		{"its tables", "/api/agents/v1/matters/" + m + "/tables"}, {"its activity", "/api/core/v1/matters/" + p.matters[0] + "/activity"},
	}
	switch k := i % len(all); k {
	case 0, 1:
		return all[k][0], all[k][1], ""
	case len(all) - 1:
		return all[k][0], all[k][1], p.matters[0]
	default:
		return all[k][0], all[k][1], m
	}
}

// level has that many people read until the time is up. Every invented person
// owns some matters, and reads the activity of one they own.
func (l *load) level(people int, until time.Time) (all []result) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	for n := range people {
		p := l.crowd[n%len(l.crowd)]
		wg.Go(func() {
			var mine []result
			for i := n; time.Now().Before(until); i++ {
				what, path, matter := l.reads(p, i)
				r := timed(what, func() int { _, code := l.get(p, path); return code })
				if r.code != http.StatusOK {
					r.who, r.of = p.id, matter
				}
				mine = append(mine, r)
			}
			mu.Lock()
			all = append(all, mine...)
			mu.Unlock()
		})
	}
	wg.Wait()
	return all
}

func (l *load) reading() error {
	header()
	for _, people := range []int{1, 10, 25, 50, 100, 200} {
		all := l.level(people, time.Now().Add(l.each))
		line(fmt.Sprint(people), all, l.each)
		if people == 50 {
			byName(all, l.each)
		}
	}
	return nil
}

// working makes and changes things at a steady pace, as a busy morning would:
// a matter, a colleague on it, a file through every step of reading, the trash.
func (l *load) working(ctx context.Context) error {
	conn, err := rpc.Dial(env("CORE_FILES_ADDR", "127.0.0.1:9090"))
	if err != nil {
		return err
	}
	defer conn.Close()
	jobs := corepb.NewFileJobServiceClient(conn)
	var together sync.Mutex
	var all []result
	var wg sync.WaitGroup
	until := time.Now().Add(2 * l.each)
	for w := range 20 {
		p, colleague := l.crowd[1+w], l.crowd[100+w]
		// A new matter goes to the client of one they own, which they can see.
		var client string
		if err := l.db.QueryRow(ctx, `SELECT client_id::text FROM core.matters WHERE id = $1`, p.matters[0]).Scan(&client); err != nil {
			return err
		}
		wg.Go(func() {
			var mine []result
			for time.Now().Before(until) {
				var matter, file struct{ ID string }
				mine = append(mine, timed("new matter", func() int {
					return l.post(p, http.MethodPost, "/api/core/v1/matters", map[string]string{"clientId": client, "name": "Load matter " + uuid.NewString()[:8], "kind": "contract"}, &matter)
				}))
				if matter.ID == "" {
					time.Sleep(time.Second) // a refusal must not turn into a flood
					continue
				}
				mine = append(mine, timed("add a colleague", func() int {
					return l.post(p, http.MethodPut, "/api/core/v1/matters/"+matter.ID+"/members/"+colleague.id, map[string]string{"role": "editor"}, nil)
				}))
				files := "/api/core/v1/matters/" + matter.ID + "/files"
				mine = append(mine, timed("add a file", func() int {
					return l.post(p, http.MethodPost, files, map[string]any{"name": "letter.pdf", "bytes": 1000}, &file)
				}))
				if file.ID == "" {
					continue
				}
				sum := sha256.Sum256([]byte(file.ID))
				mine = append(mine, timed("file job: fingerprint", func() int {
					return rpcCode(jobs.NoteFingerprint(ctx, &corepb.NoteFingerprintRequest{FileId: file.ID, Sha256: sum[:]}))
				}))
				for _, s := range []string{"checking", "reading", "indexing", "ready"} {
					mine = append(mine, timed("file job: progress", func() int {
						return rpcCode(jobs.ReportProgress(ctx, &corepb.ReportProgressRequest{FileId: file.ID, Status: s, Pages: 3}))
					}))
				}
				trash := "/api/core/v1/matters/" + matter.ID + "/trash/" + file.ID
				mine = append(mine, timed("trash a file", func() int { return l.post(p, http.MethodPut, trash, nil, nil) }))
				mine = append(mine, timed("bring it back", func() int { return l.post(p, http.MethodDelete, trash, nil, nil) }))
			}
			together.Lock()
			all = append(all, mine...)
			together.Unlock()
		})
	}
	reads := l.level(50, until) // reading goes on at the same time, as it would
	wg.Wait()
	fmt.Println("20 people working while 50 read, for", 2*l.each)
	header()
	byName(all, 2*l.each)
	line("reading meanwhile", reads, 2*l.each)
	return nil
}

func rpcCode[T any](_ T, err error) int {
	if err != nil {
		return http.StatusInternalServerError
	}
	return http.StatusOK
}

// adminChanges makes the big access changes while 50 people read, and says how
// long each took, how often statements waited on a lock, and what reading felt.
func (l *load) adminChanges(ctx context.Context) error {
	admin := l.crowd[0]
	if !admin.admin {
		return errors.New("the first invented person must be the admin")
	}
	var group, client, outsider string
	if err := l.db.QueryRow(ctx, `
		SELECT g.id::text, (SELECT id::text FROM core.clients WHERE firm_id = $1 AND name = 'Client 1'),
		  (SELECT p.id::text FROM core.people p WHERE p.firm_id = $1 AND NOT p.is_admin AND NOT EXISTS
		    (SELECT 1 FROM core.group_members m WHERE m.group_id = g.id AND m.person_id = p.id) ORDER BY p.email LIMIT 1)
		FROM core.groups g WHERE g.firm_id = $1 AND g.name = 'Group 1'`, l.firm).Scan(&group, &client, &outsider); err != nil {
		return err
	}
	wall := uuid.NewString()
	steps := []struct {
		what, method, path string
		body               any
	}{
		{"someone joins the 500-person group", http.MethodPut, "/api/core/v1/groups/" + group + "/members/" + outsider, nil},
		{"they leave it again", http.MethodDelete, "/api/core/v1/groups/" + group + "/members/" + outsider, nil},
		{"a wall: that group from a client of 300 matters", http.MethodPost, "/api/core/v1/ethical-walls", map[string]string{"id": wall, "groupId": group, "clientId": client, "reason": "an invented conflict"}},
		{"the wall is lifted", http.MethodDelete, "/api/core/v1/ethical-walls/" + wall, nil},
	}
	header()
	line("reading, nothing changing", l.level(50, time.Now().Add(l.each)), l.each)
	for _, s := range steps {
		done := make(chan []result)
		until := time.Now().Add(l.each)
		go func() { done <- l.level(50, until) }()
		time.Sleep(l.each / 3)
		stop, waits := make(chan struct{}), make(chan int)
		go func() { waits <- l.lockWaits(ctx, stop) }()
		r := timed(s.what, func() int { return l.post(admin, s.method, s.path, s.body, nil) })
		close(stop)
		seen := <-waits
		fmt.Printf("%s: %s (answer %d), %d lock waits seen\n", s.what, r.took.Round(time.Millisecond), r.code, seen)
		reads := <-done
		line("  reading meanwhile", reads, l.each)
		l.explain(ctx, reads, group, client)
	}
	return nil
}

// lockWaits counts, every 50 ms, the statements waiting on a lock.
func (l *load) lockWaits(ctx context.Context, stop chan struct{}) (seen int) {
	watch, err := loadDB(ctx)
	if err != nil {
		return -1
	}
	defer watch.Close(ctx)
	for {
		select {
		case <-stop:
			return seen
		case <-time.After(50 * time.Millisecond):
			var n int
			_ = watch.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = $1 AND wait_event_type = 'Lock'`, Name).Scan(&n)
			seen += n
		}
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func header() {
	fmt.Printf("%-50s %9s %9s %9s %9s %8s\n", "", "a second", "half", "19 of 20", "slowest", "failed")
}

func byName(all []result, each time.Duration) {
	var names []string
	for _, r := range all {
		if !slices.Contains(names, r.what) {
			names = append(names, r.what)
		}
	}
	slices.Sort(names)
	for _, n := range names {
		line("  "+n, slices.DeleteFunc(slices.Clone(all), func(r result) bool { return r.what != n }), each)
	}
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
	fmt.Printf("%-50s %9.0f %9s %9s %9s %8d\n", name, float64(len(all))/each.Seconds(), at(.5), at(.95), at(1), failed)
}

// explain says why reads failed during a change: a 404 for a person of the walled
// group, of a matter of the walled client, is the wall working. Anything else is
// listed as it came.
func (l *load) explain(ctx context.Context, reads []result, group, client string) {
	walled, other := 0, map[string]int{}
	for _, r := range reads {
		if r.code == http.StatusOK {
			continue
		}
		var behind bool
		if r.code == http.StatusNotFound && r.of != "" {
			_ = l.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.group_members WHERE group_id = $1 AND person_id = $2)
				AND EXISTS (SELECT 1 FROM core.matters WHERE id = $3 AND client_id = $4)`, group, r.who, r.of, client).Scan(&behind)
		}
		if behind {
			walled++
		} else {
			other[fmt.Sprintf("%d %s", r.code, r.what)]++
		}
	}
	if walled > 0 {
		fmt.Printf("  %d reads failed as they should: people of the walled group, opening a matter of the walled client\n", walled)
	}
	for why, n := range other {
		fmt.Printf("  %d reads failed otherwise: %s\n", n, why)
	}
}
