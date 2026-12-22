// Package usage says for which firm, person and matter a model call is made, so
// that it can be counted. It carries IDs only and decides nothing about access.
package usage

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"legalai.local/legalai/libs/go/authz"
)

const header, workHeader = "x-legalai-for", "x-legalai-work"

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
		p.Store(&For{who.FirmID(), who.PersonID(), matter})
	}
}

// With is Track and Set in one.
func With(ctx context.Context, who authz.AccessScope, matter uuid.UUID) context.Context {
	ctx = Track(ctx)
	Set(ctx, who, matter)
	return ctx
}

type workKey struct{}

// Work names the piece of work a model call belongs to, such as "question:<id>" or
// "table:<id>/<column>", so that the record of the call can be found from it.
func Work(ctx context.Context, kind string, id uuid.UUID, part ...string) context.Context {
	w := kind + ":" + id.String()
	if len(part) > 0 && part[0] != "" {
		w += "/" + part[0]
	}
	return context.WithValue(ctx, workKey{}, w)
}

var work = regexp.MustCompile(`^[a-z_]{1,20}:[0-9a-f-]{36}(/[a-z0-9_-]{1,40})?$`)

// Carry keeps the work an incoming call names for the model calls it makes in
// turn, as when search turns an agent's query into numbers.
func Carry(ctx context.Context) context.Context {
	if w := WorkFrom(ctx); w != "" {
		return context.WithValue(ctx, workKey{}, w)
	}
	return ctx
}

// DialWork sends only the work's name, to a service such as search that makes
// model calls for its callers.
func DialWork() []grpc.DialOption {
	send := func(ctx context.Context) context.Context {
		if w, ok := ctx.Value(workKey{}).(string); ok {
			return metadata.AppendToOutgoingContext(ctx, workHeader, w)
		}
		return ctx
	}
	return []grpc.DialOption{
		grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, in, out any, c *grpc.ClientConn, call grpc.UnaryInvoker, o ...grpc.CallOption) error {
			return call(send(ctx), method, in, out, c, o...)
		}),
		grpc.WithChainStreamInterceptor(func(ctx context.Context, d *grpc.StreamDesc, c *grpc.ClientConn, method string, open grpc.Streamer, o ...grpc.CallOption) (grpc.ClientStream, error) {
			return open(send(ctx), d, c, method, o...)
		}),
	}
}

// WorkFrom reads it in the model gateway. Anything not of that shape is dropped.
func WorkFrom(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	if v := md.Get(workHeader); len(v) == 1 && work.MatchString(v[0]) {
		return v[0]
	}
	return ""
}

func pass(ctx context.Context) context.Context {
	if w, ok := ctx.Value(workKey{}).(string); ok {
		ctx = metadata.AppendToOutgoingContext(ctx, workHeader, w)
	}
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
