package usage

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/metadata"

	"legalai.local/legalai/libs/go/authz"
)

func TestACallSaysWhomItIsFor(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	firm, person, matter := uuid.New(), uuid.New(), uuid.New()
	token, _ := authz.Issue(key, firm, person, time.Now())
	who, err := authz.Verify(pub, token)
	if err != nil {
		t.Fatal(err)
	}
	arrive := func(ctx context.Context) (For, bool) {
		md, _ := metadata.FromOutgoingContext(pass(ctx))
		return From(metadata.NewIncomingContext(context.Background(), md))
	}
	if f, ok := arrive(With(context.Background(), who, matter)); !ok || f != (For{firm, person, matter}) {
		t.Errorf("got %v, %v", f, ok)
	}
	// A background step learns it after the context was made, also in contexts below it.
	ctx, cancel := context.WithCancel(Track(context.Background()))
	defer cancel()
	if _, ok := arrive(ctx); ok {
		t.Error("nobody was named yet")
	}
	Set(ctx, who, uuid.Nil)
	if f, ok := arrive(ctx); !ok || f.Matter != uuid.Nil || f.Firm != firm {
		t.Errorf("got %v, %v", f, ok)
	}
	if _, ok := arrive(context.Background()); ok {
		t.Error("a call for nobody was charged")
	}
	for _, bad := range []string{"", "x", "a/b/c", uuid.Nil.String() + "/" + person.String() + "/" + matter.String()} {
		if _, ok := From(metadata.NewIncomingContext(context.Background(), metadata.Pairs(header, bad))); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
