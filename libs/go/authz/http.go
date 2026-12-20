package authz

import (
	"context"
	"crypto/ed25519"
	"io"
	"net/http"
	"slices"
)

type contextKey struct{}

// Require lets a request in only with a scope signed by core, so reaching a
// service without passing the gateway gives nothing. It also limits body size. A
// reviewer is told "not found", except on the paths named here.
func Require(key ed25519.PublicKey, reviewersToo ...string) func(http.Handler) http.Handler {
	return guard(key, func(role, path string) bool { return role == "" || slices.Contains(reviewersToo, path) })
}

// RequireReviewer lets in reviewers and tells everyone else "not found".
func RequireReviewer(key ed25519.PublicKey) func(http.Handler) http.Handler {
	return guard(key, func(role, _ string) bool { return role == reviewer })
}

func guard(key ed25519.PublicKey, allowed func(role, path string) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s, role, err := verify(key, r.Header.Get(Header))
			if err == nil && !allowed(role, r.URL.Path) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":"not found"}`)
				return
			}
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":"sign in first"}`)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, s)))
		})
	}
}

// From returns the scope set by Require. Without one it is not valid, and the
// database refuses it.
func From(ctx context.Context) AccessScope {
	s, _ := ctx.Value(contextKey{}).(AccessScope)
	return s
}
