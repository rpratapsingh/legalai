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
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/tenantdb"
)

const (
	sessionCookie = "legalai_session"
	flowCookie    = "legalai_signin"
	flowPath      = "/api/core/v1/auth"
)

type Config struct {
	Issuer, ClientID, ClientSecret, RedirectURL, HomeURL string
	SecureCookies                                        bool
	PerMinute                                            int // requests one person may make, counted by each copy; 0 for no limit
}

type Handler struct {
	db     *tenantdb.DB
	key    ed25519.PrivateKey
	cfg    Config
	oauth  oauth2.Config
	verify *oidc.IDTokenVerifier
	pace   *pace
}

func New(ctx context.Context, db *tenantdb.DB, key ed25519.PrivateKey, cfg Config) (*Handler, error) {
	p, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, err
	}
	return &Handler{pace: newPace(cfg.PerMinute), db: db, key: key, cfg: cfg, verify: p.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		oauth: oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: p.Endpoint(), RedirectURL: cfg.RedirectURL, Scopes: []string{oidc.ScopeOpenID, "email"}}}, nil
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

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	state, nonce, verifier := random(), random(), oauth2.GenerateVerifier()
	http.SetCookie(w, h.cookie(flowCookie, state+"|"+nonce+"|"+verifier, flowPath, 600))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, h.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func (h *Handler) Callback(w http.ResponseWriter, r *http.Request) {
	deny := func(why string) {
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
	if len(part) != 3 || subtle.ConstantTimeCompare([]byte(part[0]), []byte(r.URL.Query().Get("state"))) != 1 {
		deny("state mismatch")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tok, err := h.oauth.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(part[2]))
	if err != nil {
		deny("code exchange failed")
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	id, err := h.verify.Verify(ctx, raw)
	if err != nil || subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(part[1])) != 1 {
		deny("identity token not valid")
		return
	}
	var who struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	if err := id.Claims(&who); err != nil || !who.Verified {
		deny("email not verified by the firm")
		return
	}
	session, ok := random(), false
	err = h.db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT core.start_session($1,$2)`, who.Email, digest(session)).Scan(&ok)
	})
	if err != nil || !ok {
		deny("no active account")
		return
	}
	http.SetCookie(w, h.cookie(sessionCookie, session, "/", 12*3600))
	http.Redirect(w, r, h.cfg.HomeURL, http.StatusFound)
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
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var firm, user uuid.UUID
	var reviewer bool
	err = h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT firm, person, reviewer FROM core.session_identity($1)`, digest(c.Value)).Scan(&firm, &user, &reviewer)
	})
	if err == nil && !h.pace.allow(user, time.Now()) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if err == nil {
		issue, token := authz.Issue, ""
		if reviewer {
			issue = authz.IssueReviewer
		}
		if token, err = issue(h.key, firm, user, time.Now()); err == nil {
			w.Header().Set(authz.Header, token)
			w.WriteHeader(http.StatusOK)
			return
		}
	}
	w.WriteHeader(http.StatusUnauthorized)
}
