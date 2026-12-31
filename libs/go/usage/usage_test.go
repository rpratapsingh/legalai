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

func TestAWorkKeepsItsNameAcrossServices(t *testing.T) {
	id := uuid.New()
	arrive := func(ctx context.Context) context.Context {
		md, _ := metadata.FromOutgoingContext(pass(ctx))
		return metadata.NewIncomingContext(context.Background(), md)
	}
	at := arrive(Work(context.Background(), "table", id, "date"))
	if got := WorkFrom(at); got != "table:"+id.String()+"/date" {
		t.Errorf("the gateway read %q", got)
	}
	// Search carries it on to its own model calls.
	if got := WorkFrom(arrive(Carry(at))); got != "table:"+id.String()+"/date" {
		t.Errorf("after search: %q", got)
	}
	for _, bad := range []string{"table:not-an-id", "DROP:" + id.String(), "table:" + id.String() + "/" + string(make([]byte, 50))} {
		if WorkFrom(metadata.NewIncomingContext(context.Background(), metadata.Pairs(workHeader, bad))) != "" {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestACallSaysWhichTwoMattersItReads(t *testing.T) {
	one, other := uuid.New(), uuid.New()
	arrive := func(ctx context.Context) context.Context {
		md, _ := metadata.FromOutgoingContext(sendTogether(ctx))
		return metadata.NewIncomingContext(context.Background(), md)
	}
	at := arrive(Together(context.Background(), one, other))
	for name, ctx := range map[string]context.Context{"at once": at, "after search": arrive(Carry(at))} {
		if got, err := OtherFrom(ctx, one); err != nil || got != other {
			t.Errorf("%s: %v %v", name, got, err)
		}
		if got, err := OtherFrom(ctx, other); err != nil || got != one {
			t.Errorf("%s, from the other side: %v %v", name, got, err)
		}
		if _, err := OtherFrom(ctx, uuid.New()); err == nil {
			t.Errorf("%s: it fits a matter that is neither", name)
		}
	}
	if got, err := OtherFrom(context.Background(), one); err != nil || got != uuid.Nil {
		t.Errorf("one matter alone: %v %v", got, err)
	}
	for _, bad := range [][]string{{""}, {"x"}, {one.String()}, {one.String() + "/" + one.String()}, {one.String() + "/" + other.String(), "x"}} {
		if _, err := OtherFrom(metadata.NewIncomingContext(context.Background(), metadata.MD{togetherHeader: bad}), one); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
