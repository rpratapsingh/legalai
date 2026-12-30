package signin

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/rpcerr"
)

// Password answers whether this person can set a new password, and on a POST sends
// them to the page of the sign-in service that does it. We never see the password.
func (h *Handler) Password(w http.ResponseWriter, r *http.Request) {
	l, err := h.passwordLogin(r)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Sign in first.", http.StatusUnauthorized)
			return
		}
		slog.ErrorContext(r.Context(), "looking up a password page failed", "pg_code", rpcerr.Code(err))
		http.Error(w, "This is not available right now. Try again.", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]bool{"page": l != nil})
		return
	}
	if l == nil {
		http.Error(w, "Your firm's own login keeps your password. Change it there.", http.StatusNotFound)
		return
	}
	h.send(w, r, l, "", l.PasswordPath)
}

// passwordLogin is the login that keeps this person's password, or nil when they sign
// in another way or it has no page for one.
func (h *Handler) passwordLogin(r *http.Request) (*login, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, pgx.ErrNoRows
	}
	var firm, person uuid.UUID
	if err := h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT firm, person FROM core.session_identity($1)`, digest(c.Value)).Scan(&firm, &person)
	}); err != nil {
		return nil, err
	}
	who, err := h.scope(firm, person)
	if err != nil {
		return nil, err
	}
	var byPassword bool
	var name string
	if err := h.db.Read(r.Context(), who, func(tx pgx.Tx) error {
		return h.waysOf(r.Context(), tx, &byPassword, &name)
	}); err != nil {
		return nil, err
	}
	l := h.logins[name]
	if !byPassword || name != Main && name != Code || l == nil || l.PasswordPath == "" {
		return nil, nil
	}
	return l, nil
}

func (h *Handler) waysOf(ctx context.Context, tx pgx.Tx, byPassword *bool, name *string) error {
	return tx.QueryRow(ctx, `SELECT f.password_login, core.login_for_address(u.email) FROM core.people u JOIN core.firms f ON f.id = u.firm_id WHERE u.id = core.me()`).Scan(byPassword, name)
}

// scope is the person's own identity, signed and checked like any other.
func (h *Handler) scope(firm, person uuid.UUID) (authz.AccessScope, error) {
	token, err := authz.Issue(h.key, firm, person, time.Now())
	if err != nil {
		return authz.AccessScope{}, err
	}
	return authz.Verify(h.key.Public().(ed25519.PublicKey), token)
}
