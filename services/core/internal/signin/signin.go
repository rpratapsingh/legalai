// Package signin sends people to their firm's own login and keeps the session.
// We never see a password.
package signin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/services/core/internal/pace"
)

const (
	sessionCookie = "legalai_session"
	flowCookie    = "legalai_signin"
	flowPath      = "/api/core/v1/auth"
)

// Provider is one login, such as a firm's own directory. IDP names the firm's
// directory at a service that stands in front of several, such as Amazon Cognito.
// PasswordPath is where that service lets someone set a new password, on the same
// host as its sign-in page. Empty when it has no such page.
type Provider struct{ Name, Issuer, ClientID, ClientSecret, IDP, PasswordPath string }

type Config struct {
	Main                 Provider
	More                 []Provider
	RedirectURL, HomeURL string
	SecureCookies        bool
	PerMinute            int // requests one person may make, counted by each copy; 0 for no limit
}

type Handler struct {
	db     *firmdb.DB
	key    ed25519.PrivateKey
	cfg    Config
	logins map[string]*login
	pace   *pace.Limit
}

// login asks the provider where its pages and keys are the first time someone
// needs them, so one firm's login being away stops nobody else.
type login struct {
	Provider
	redirect string
	last     context.Context
	mu       sync.Mutex
	oauth    *oauth2.Config
	verify   *oidc.IDTokenVerifier
}

func (l *login) ready() (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.oauth == nil {
		// The client bounds each call, because the context must outlive this one.
		ctx := oidc.ClientContext(l.last, &http.Client{Timeout: 5 * time.Second})
		if l.Name == Microsoft {
			ctx = oidc.InsecureIssuerURLContext(ctx, l.issuers()) // who() checks the issuer of each token instead
		}
		p, err := oidc.NewProvider(ctx, l.Issuer)
		if err != nil {
			return nil, nil, err
		}
		l.verify = p.Verifier(&oidc.Config{ClientID: l.ClientID, SkipIssuerCheck: l.Name == Microsoft})
		l.oauth = &oauth2.Config{ClientID: l.ClientID, ClientSecret: l.ClientSecret, Endpoint: p.Endpoint(), RedirectURL: l.redirect, Scopes: []string{oidc.ScopeOpenID, "email", "profile"}}
	}
	return l.oauth, l.verify, nil
}

func New(ctx context.Context, db *firmdb.DB, key ed25519.PrivateKey, cfg Config) (*Handler, error) {
	h := &Handler{pace: pace.New(cfg.PerMinute), db: db, key: key, cfg: cfg, logins: map[string]*login{}}
	cfg.Main.Name = Main
	for _, p := range cfg.More {
		if p.Name == Microsoft && !strings.Contains(p.Issuer, "/organizations/") {
			return nil, errors.New("the Microsoft login needs the issuer for organizations")
		}
	}
	for _, p := range append([]Provider{cfg.Main}, cfg.More...) {
		if p.Name == "" || p.Issuer == "" || p.ClientID == "" || strings.Contains(p.Name, "|") || h.logins[p.Name] != nil {
			return nil, errors.New("each login needs its own name, an issuer and a client ID")
		}
		h.logins[p.Name] = &login{Provider: p, redirect: cfg.RedirectURL, last: ctx}
	}
	_, _, err := h.logins[Main].ready()
	return h, err
}

// Providers reads the logins of single firms from a setting. Empty means none.
func Providers(raw string) (out []Provider, err error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, errors.New("SIGNIN_PROVIDERS is not a JSON list") // the error could quote a secret
	}
	return out, nil
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails; the runtime stops the program instead
	return base64.RawURLEncoding.EncodeToString(b)
}

func digest(v string) []byte { h := sha256.Sum256([]byte(v)); return h[:] }

func (h *Handler) cookie(name, value, path string, age int) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: path, MaxAge: age, HttpOnly: true, Secure: h.cfg.SecureCookies, SameSite: http.SameSiteLaxMode}
}

// Login sends someone to their firm's login. The address comes in the body of a
// form, never in the link, so it does not end up in logs.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	name, to := Main, ""
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.PostFormValue("to") == "word" { // the only other place to return to
			to = "word"
		}
		if way := r.PostFormValue("way"); way == Microsoft || way == Google {
			name = way
		} else if err := h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `SELECT core.login_for_address($1)`, strings.TrimSpace(r.PostFormValue("email"))).Scan(&name)
		}); err != nil {
			slog.ErrorContext(r.Context(), "looking up a login failed")
			http.Error(w, "Sign-in is not available right now. Try again.", http.StatusServiceUnavailable)
			return
		}
	}
	l := h.logins[name]
	if l == nil {
		slog.ErrorContext(r.Context(), "a firm names a login that is not set up", "login", name)
		http.Error(w, "Sign-in is not available right now. Try again.", http.StatusServiceUnavailable)
		return
	}
	h.send(w, r, l, to, "")
}

// send starts a sign-in at a login, or at another page of the same service that ends
// in one.
func (h *Handler) send(w http.ResponseWriter, r *http.Request, l *login, to, path string) {
	oauth, _, err := l.ready()
	if err != nil {
		slog.ErrorContext(r.Context(), "a login does not answer", "login", l.Name)
		http.Error(w, "Your firm's login does not answer right now. Try again.", http.StatusServiceUnavailable)
		return
	}
	age := 600
	if path != "" {
		age = 1800 // a code has to arrive by email first
	}
	state, nonce, verifier := random(), random(), oauth2.GenerateVerifier()
	http.SetCookie(w, h.cookie(flowCookie, strings.Join([]string{state, nonce, verifier, l.Name, to}, "|"), flowPath, age))
	w.Header().Set("Cache-Control", "no-store")
	extra := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if l.IDP != "" {
		extra = append(extra, oauth2.SetAuthURLParam("identity_provider", l.IDP))
	}
	page, err := url.Parse(oauth.AuthCodeURL(state, extra...))
	if err != nil {
		slog.ErrorContext(r.Context(), "a login names a page that is not an address", "login", l.Name)
		http.Error(w, "Sign-in is not available right now. Try again.", http.StatusServiceUnavailable)
		return
	}
	if path != "" {
		page.Path = path
	}
	http.Redirect(w, r, page.String(), http.StatusSeeOther)
}

func (h *Handler) Callback(w http.ResponseWriter, r *http.Request) {
	deny := func(why string) {
		telemetry.SignIns.WithLabelValues("refused").Inc()
		slog.WarnContext(r.Context(), "sign-in refused", "reason", why)
		http.Error(w, "Sign-in didn't work. Try again.", http.StatusUnauthorized)
	}
	c, err := r.Cookie(flowCookie)
	if err != nil {
		deny("no sign-in in progress")
		return
	}
	http.SetCookie(w, h.cookie(flowCookie, "", flowPath, -1))
	part := strings.Split(c.Value, "|")
	if len(part) != 5 || subtle.ConstantTimeCompare([]byte(part[0]), []byte(r.URL.Query().Get("state"))) != 1 {
		deny("state mismatch")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	l := h.logins[part[3]]
	if l == nil {
		deny("unknown login")
		return
	}
	oauth, verify, err := l.ready()
	if err != nil {
		deny("the login does not answer")
		return
	}
	tok, err := oauth.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(part[2]))
	if err != nil {
		deny("code exchange failed")
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	id, err := verify.Verify(ctx, raw)
	if err != nil || subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(part[1])) != 1 {
		deny("identity token not valid")
		return
	}
	email, proof, err := l.who(id)
	if err != nil {
		deny(err.Error())
		return
	}
	home := h.cfg.HomeURL
	if part[4] == "word" {
		home = strings.TrimSuffix(home, "/") + "/" + addinPage
	}
	// The database checks that this login may speak for this address.
	session, ok := random(), false
	err = h.db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT core.start_session($1,$2,$3,$4)`, email, digest(session), l.Name, proof).Scan(&ok)
	})
	if err != nil {
		deny("the session could not be saved")
		return
	}
	if !ok { // the same answer whether the account, the firm or the way is wrong
		telemetry.SignIns.WithLabelValues("refused").Inc()
		slog.WarnContext(r.Context(), "sign-in refused", "reason", "no active account for this login")
		http.Redirect(w, r, home+"?signin=refused", http.StatusFound)
		return
	}
	telemetry.SignIns.WithLabelValues("ok").Inc()
	http.SetCookie(w, h.cookie(sessionCookie, session, "/", 12*3600))
	http.Redirect(w, r, home, http.StatusFound)
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `SELECT core.end_session($1)`, digest(c.Value))
			return err
		}); err != nil {
			http.Error(w, "Couldn't sign out. Try again.", http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(w, h.cookie(sessionCookie, "", "/", -1))
	w.WriteHeader(http.StatusNoContent)
}

// Check answers the gateway: is this session good, and whose is it? It runs on
// a separate port that is never routed from outside.
func (h *Handler) Check(w http.ResponseWriter, r *http.Request) {
	question, args := `SELECT firm, person, reviewer FROM core.session_identity($1)`, ""
	if key, ok := bearer(r); ok { // the Word add-in; a cookie that came along does not count
		if !addinMay(r.Method, strings.TrimPrefix(r.URL.Path, "/internal/session")) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		question, args = `SELECT firm, person, false FROM core.addin_identity($1)`, key
	} else if c, err := r.Cookie(sessionCookie); err == nil {
		args = c.Value
	} else {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var firm, person uuid.UUID
	var reviewer bool
	err := h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), question, digest(args)).Scan(&firm, &person, &reviewer)
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		// Our fault, not the person's: signing everyone out during a short
		// database outage would lose their work. The gateway passes 503 on.
		slog.ErrorContext(r.Context(), "session check failed", "pg_code", rpcerr.Code(err))
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if err == nil && !h.pace.Allow(person, time.Now()) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if err == nil {
		sign, token := authz.Issue, ""
		if reviewer {
			sign = authz.IssueReviewer
		}
		if token, err = sign(h.key, firm, person, time.Now()); err != nil {
			slog.ErrorContext(r.Context(), "session check could not sign")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set(authz.Header, token)
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusUnauthorized)
}
