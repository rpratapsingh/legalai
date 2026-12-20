// Package usage says for which firm, person and matter a model call is made, so
// that it can be counted. It carries IDs only and decides nothing about access.
package usage

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"legalai.local/legalai/libs/go/authz"
)

const header = "x-legalai-for"

// For is whom a call is counted for. Matter is the zero ID when there is none.
type For struct{ Firm, Person, Matter uuid.UUID }

type key struct{}

// Track prepares a context whose owner is not known yet, such as that of a
// background step. Set fills it in.
func Track(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, new(atomic.Pointer[For]))
}

func Set(ctx context.Context, who authz.AccessScope, matter uuid.UUID) {
	if p, ok := ctx.Value(key{}).(*atomic.Pointer[For]); ok {
		p.Store(&For{who.FirmID(), who.UserID(), matter})
	}
}

// With is Track and Set in one.
func With(ctx context.Context, who authz.AccessScope, matter uuid.UUID) context.Context {
	ctx = Track(ctx)
	Set(ctx, who, matter)
	return ctx
}

func pass(ctx context.Context) context.Context {
	p, ok := ctx.Value(key{}).(*atomic.Pointer[For])
	if !ok {
		return ctx
	}
	f := p.Load()
	if f == nil {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, header, f.Firm.String()+"/"+f.Person.String()+"/"+f.Matter.String())
}

// Dial makes a connection to the model gateway say whom each call is for.
func Dial() []grpc.DialOption {
	return []grpc.DialOption{
		grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, in, out any, c *grpc.ClientConn, call grpc.UnaryInvoker, o ...grpc.CallOption) error {
			return call(pass(ctx), method, in, out, c, o...)
		}),
		grpc.WithChainStreamInterceptor(func(ctx context.Context, d *grpc.StreamDesc, c *grpc.ClientConn, method string, open grpc.Streamer, o ...grpc.CallOption) (grpc.ClientStream, error) {
			return open(pass(ctx), d, c, method, o...)
		}),
	}
}

// From reads it in the model gateway. False means nobody is charged, as when the
// public law library is indexed.
func From(ctx context.Context) (f For, ok bool) {
	md, _ := metadata.FromIncomingContext(ctx)
	v := md.Get(header)
	if len(v) != 1 {
		return f, false
	}
	part := strings.Split(v[0], "/")
	if len(part) != 3 {
		return f, false
	}
	for i, to := range []*uuid.UUID{&f.Firm, &f.Person, &f.Matter} {
		id, err := uuid.Parse(part[i])
		if err != nil {
			return For{}, false
		}
		*to = id
	}
	return f, f.Firm != uuid.Nil && f.Person != uuid.Nil
}
