package authz

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// A reviewer works for us and sees public law. No service of a firm may accept
// one, and none has to remember to check.
func TestAReviewerReachesNoFirm(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	lawyer, _ := Issue(key, uuid.New(), uuid.New(), time.Now())
	ours, err := IssueReviewer(key, uuid.New(), uuid.New(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Verify(pub, ours); !errors.Is(err, ErrReviewer) || s.Valid() {
		t.Errorf("a firm's service accepted a reviewer: %v %v", s, err)
	}
	in := metadata.NewIncomingContext(context.Background(), metadata.Pairs(metadataKey, ours))
	if _, err := RequireGRPC(pub)(in, nil, nil, func(context.Context, any) (any, error) { t.Error("let in"); return nil, nil }); status.Code(err) != codes.Unauthenticated {
		t.Errorf("an internal call accepted a reviewer: %v", err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !From(r.Context()).Valid() {
			t.Error("let in without an identity")
		}
	})
	firm, review := Require(pub, "/v1/me")(ok), RequireReviewer(pub)(ok)
	for _, c := range []struct {
		name  string
		to    http.Handler
		path  string
		token string
		want  int
	}{
		{"lawyer at a firm page", firm, "/v1/clients", lawyer, 200},
		{"reviewer at a firm page", firm, "/v1/clients", ours, 404},
		{"reviewer asking who they are", firm, "/v1/me", ours, 200},
		{"reviewer below an open path", firm, "/v1/me/clients", ours, 404},
		{"reviewer at the review", review, "/v1/law-review", ours, 200},
		{"lawyer at the review", review, "/v1/law-review", lawyer, 404},
		{"nobody at the review", review, "/v1/law-review", "", 401},
		{"nobody at a firm page", firm, "/v1/me", "", 401},
	} {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Header.Set(Header, c.token)
		w := httptest.NewRecorder()
		if c.to.ServeHTTP(w, r); w.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, w.Code, c.want)
		}
	}
}
