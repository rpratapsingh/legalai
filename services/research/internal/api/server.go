package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"legalai.local/legalai/libs/go/rpcerr"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/later"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/services/research/internal/threads"
)

type server struct {
	law     cpb.CorpusServiceClient
	files   spb.SearchServiceClient
	records mpb.RecordServiceClient
	threads *threads.Service
	poll    time.Duration
}

const (
	heartbeat = 15 * time.Second
	// A stream ends after this and the browser reconnects through the gateway,
	// so a session that was cut off cannot keep watching.
	longest = 2 * time.Minute
)

var errInvalid = errors.New("invalid input")

func New(t *threads.Service, law cpb.CorpusServiceClient, files spb.SearchServiceClient, records mpb.RecordServiceClient, key ed25519.PublicKey) http.Handler {
	s := &server{law: law, files: files, records: records, threads: t, poll: 300 * time.Millisecond}
	r := chi.NewRouter()
	r.Use(telemetry.HTTP)
	r.Use(http.NewCrossOriginProtection().Handler, authz.Require(key))
	bad := func(w http.ResponseWriter, _ *http.Request, _ error) { problem(w, 400, "the request is not valid") }
	r.Get("/v1/questions/{questionId}/events", s.stream)
	return HandlerWithOptions(NewStrictHandlerWithOptions(s, nil, StrictHTTPServerOptions{RequestErrorHandlerFunc: bad, ResponseErrorHandlerFunc: fail}),
		ChiServerOptions{BaseRouter: r, ErrorHandlerFunc: bad})
}

func problem(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errInvalid) {
		problem(w, http.StatusBadRequest, "the request is not valid")
		return
	}
	kind := rpcerr.Of(err)
	if kind == rpcerr.Failed {
		// The error may quote stored values, so only its kind is logged.
		slog.ErrorContext(r.Context(), "request failed", "route", chi.RouteContext(r.Context()).RoutePattern(), "pg_code", rpcerr.Code(err))
	}
	code, words := rpcerr.HTTP(kind)
	problem(w, code, words)
}

func (s *server) Ask(ctx context.Context, r AskRequestObject) (AskResponseObject, error) {
	text := strings.TrimSpace(r.Body.Text)
	if text == "" || utf8.RuneCountInString(text) > 2000 || strings.ContainsRune(text, 0) || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	lookIn := "both"
	if r.Body.LookIn != nil {
		if lookIn = string(*r.Body.LookIn); lookIn != "both" && lookIn != "files" && lookIn != "law" {
			return nil, errInvalid
		}
	}
	thread, err := s.threads.Start(ctx, authz.From(ctx), threads.Ask{ID: r.Body.Id, Matter: r.MatterId, Thread: r.Body.ThreadId, Text: text, Confirmed: r.Body.Confirmed != nil && *r.Body.Confirmed, LookIn: lookIn})
	return Ask202JSONResponse{QuestionId: r.Body.Id, ThreadId: thread}, err
}

func (s *server) Stop(ctx context.Context, r StopRequestObject) (StopResponseObject, error) {
	return Stop204Response{}, s.threads.Stop(ctx, authz.From(ctx), r.QuestionId)
}

func (s *server) ListThreads(ctx context.Context, r ListThreadsRequestObject) (ListThreadsResponseObject, error) {
	var out []ThreadSummary
	// Access is checked on the main database; the list may come from a reader that lags.
	if err := s.threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM core.matter_access WHERE matter_id=$1`, r.MatterId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	err := s.threads.DB.Read(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT created_at, id, title FROM research.threads WHERE matter_id=$1 ORDER BY created_at DESC, id LIMIT 200`, r.MatterId)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (t ThreadSummary, err error) {
			return t, row.Scan(&t.CreatedAt, &t.Id, &t.Title)
		})
		return err
	})
	return ListThreads200JSONResponse{Threads: out}, err
}

func (s *server) GetThread(ctx context.Context, r GetThreadRequestObject) (GetThreadResponseObject, error) {
	out := Thread{Id: r.ThreadId, Questions: []Question{}}
	err := s.threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT matter_id, title FROM research.threads WHERE id=$1`, r.ThreadId).Scan(&out.MatterId, &out.Title); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT q.id, q.body, q.asked_at, q.status, q.removed, q.keyword_only, q.look_in, q.sources_read, q.removed_why, q.retried, q.ask_next, COALESCE((SELECT jsonb_agg(jsonb_build_object('number',p.ordinal,'text',p.body,'sources',p.sources,'warning',nullif(p.warning,''),
				'section',nullif(p.section,''),'quoted',p.quoted,'calculation',p.calculation,'table',p.answer_table) ORDER BY p.ordinal)
			FROM research.paragraphs p WHERE p.question_id=q.id),'[]') FROM research.questions q WHERE q.thread_id=$1 ORDER BY q.asked_at, q.id`, r.ThreadId)
		if err != nil {
			return err
		}
		out.Questions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (q Question, err error) {
			points := map[string]int{}
			err = row.Scan(&q.Id, &q.Text, &q.AskedAt, &q.Status, &q.Removed, &q.KeywordOnly, &q.LookIn, &q.SourcesRead, &points, &q.Retried, &q.AskNext, &q.Paragraphs)
			q.RemovedWhy = removedWhy(points)
			return q, err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	for i := range out.Questions { // after the transaction has ended
		s.addLater(ctx, out.Questions[i].Paragraphs)
		out.Questions[i].Confidence = confidence(out.Questions[i])
	}
	return GetThread200JSONResponse(out), nil
}

func (s *server) GetPassage(ctx context.Context, r GetPassageRequestObject) (GetPassageResponseObject, error) {
	found, err := s.law.GetContext(ctx, &cpb.GetContextRequest{Id: r.PassageId.String()})
	if err != nil {
		return nil, err
	}
	if len(found.Passages) == 0 {
		return nil, pgx.ErrNoRows
	}
	p := found.Passages[0]
	out := PassageView{Title: p.Title, Citations: p.Citations, Decided: p.Decided, BenchSize: int(p.BenchSize)}
	out.Later = laterTreatment(later.Read(ctx, s.law, []string{r.PassageId.String()}), r.PassageId.String())
	for _, p := range found.Passages {
		out.Passages = append(out.Passages, PassageText{Id: p.Id, Paragraph: int(p.Paragraph), Page: int(p.PageFrom), Text: p.Text})
	}
	return GetPassage200JSONResponse(out), nil
}

func (s *server) GetFilePassage(ctx context.Context, r GetFilePassageRequestObject) (GetFilePassageResponseObject, error) {
	found, err := s.files.GetContext(authz.Pass(ctx, authz.From(ctx)), &spb.GetContextRequest{Id: r.PassageId.String()})
	if err != nil {
		return nil, err
	}
	if len(found.Passages) == 0 {
		return nil, pgx.ErrNoRows
	}
	if _, err := s.threads.Activity.LogUse(authz.Pass(ctx, authz.From(ctx)), &corepb.LogUseRequest{MatterId: r.MatterId.String(), Action: "source.opened", ItemId: r.PassageId.String()}); err != nil {
		return nil, err
	}
	out := PassageView{Title: found.Passages[0].FileName, Citations: []string{}}
	for _, p := range found.Passages {
		out.Passages = append(out.Passages, PassageText{Id: p.Id, Page: int(p.Page), Text: p.Text})
	}
	return GetFilePassage200JSONResponse(out), nil
}

// paragraphs gives saved paragraphs the shape of the contract, which is the shape
// they are saved in.
func paragraphs(saved []threads.Paragraph) (out []Paragraph, err error) {
	raw, err := json.Marshal(saved)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Warning != nil && *out[i].Warning == "" {
			out[i].Warning = nil
		}
		if out[i].Section != nil && *out[i].Section == "" {
			out[i].Section = nil
		}
	}
	return out, nil
}

func (s *server) stream(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "questionId"))
	if err != nil {
		problem(w, 400, "the request is not valid")
		return
	}
	last, _ := strconv.Atoi(r.Header.Get("Last-Event-ID"))
	last = max(last, 0)
	out := http.NewResponseController(w)
	_ = out.SetWriteDeadline(time.Now().Add(longest + time.Minute))
	started, deadline, beat := false, time.After(longest), time.Now()
	tick := time.NewTicker(s.poll)
	defer tick.Stop()
	for {
		ps, end, err := s.threads.Next(r.Context(), authz.From(r.Context()), id, last)
		if err != nil {
			if !started {
				fail(w, r, err)
			}
			return // access was lost or the person left
		}
		if !started {
			started = true
			h := w.Header()
			h.Set("Content-Type", "text/event-stream")
			h.Set("Cache-Control", "no-store")
			h.Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, ": connected\n\n")
		}
		shown, err := paragraphs(ps)
		if err != nil {
			slog.ErrorContext(r.Context(), "a saved paragraph could not be read")
			return
		}
		s.addLater(r.Context(), shown)
		for _, p := range shown {
			b, _ := json.Marshal(p)
			fmt.Fprintf(w, "id: %d\nevent: paragraph\ndata: %s\n\n", p.Number, b)
			last, beat = p.Number, time.Now()
		}
		if end != nil {
			b, _ := json.Marshal(end)
			fmt.Fprintf(w, "event: end\ndata: %s\n\n", b)
		} else if time.Since(beat) > heartbeat {
			fmt.Fprint(w, ": still working\n\n")
			beat = time.Now()
		}
		if err := out.Flush(); err != nil || end != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline:
			return
		case <-tick.C:
		}
	}
}
