package authz

import (
	"context"
	"crypto/ed25519"
	"io"
	"net/http"
)

type contextKey struct{}

// Require lets a request in only with a scope signed by core, so reaching a
// service without passing the gateway gives nothing. It also limits body size.
func Require(key ed25519.PublicKey) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s, err := Verify(key, r.Header.Get(Header))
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
