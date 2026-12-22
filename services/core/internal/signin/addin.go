package signin

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The Word add-in opens our login in a window of its own. That window has the
// normal session, asks for a key here, and hands it to the panel.

const addinPage = "word-addin/dialog.html"

// may is all that a key opens. A stolen one must not be worth much, so the rest of
// the app answers as if nobody were signed in.
var may = map[string]*regexp.Regexp{
	http.MethodGet:  regexp.MustCompile(`^/api/(core/v1/matters|agents/v1/(matters/[0-9a-f-]{36}/contract-reviews|contract-reviews/[0-9a-f-]{36}/word))$`),
	http.MethodPost: regexp.MustCompile(`^/api/agents/v1/contract-reviews/[0-9a-f-]{36}/word$`),
	http.MethodPut:  regexp.MustCompile(`^/api/agents/v1/contract-rules/[0-9a-f-]{36}/edit$`),
}

func addinMay(method, path string) bool { return may[method] != nil && may[method].MatchString(path) }

func bearer(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// StartAddin gives a key to someone who is signed in. Other websites cannot ask
// for one: the router refuses their requests, and they could not read the answer.
func (h *Handler) StartAddin(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	key, ok := random(), false
	if err := h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT core.start_addin($1,$2)`, digest(c.Value), digest(key)).Scan(&ok)
	}); err != nil {
		slog.ErrorContext(r.Context(), "making a key for the add-in failed")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"key": key})
}

// EndAddin makes a key worthless. The session it came from stays.
func (h *Handler) EndAddin(w http.ResponseWriter, r *http.Request) {
	if key, ok := bearer(r); ok {
		if err := h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `SELECT core.end_addin($1)`, digest(key))
			return err
		}); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
