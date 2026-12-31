// Package usage says for which firm, person and matter a model call is made, so
// that it can be counted. It carries IDs only and decides nothing about access.
package usage

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"legalai.local/legalai/libs/go/authz"
)

const header, workHeader, togetherHeader = "x-legalai-for", "x-legalai-work", "x-legalai-together"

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

type togetherKey struct{}

// Together says that the calls are for a question that reads two matters, so that the
// record of each is open only to people who can open both.
func Together(ctx context.Context, one, other uuid.UUID) context.Context {
	return context.WithValue(ctx, togetherKey{}, one.String()+"/"+other.String())
}

func sendTogether(ctx context.Context) context.Context {
	if t, ok := ctx.Value(togetherKey{}).(string); ok {
		return metadata.AppendToOutgoingContext(ctx, togetherHeader, t)
	}
	return ctx
}

// OtherFrom is the matter an incoming call reads beside this one, or the zero ID when
// there is none. A header that does not fit is an error: the record of such a call
// must not be left open to people who can open only one of the two.
func OtherFrom(ctx context.Context, matter uuid.UUID) (uuid.UUID, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	v := md.Get(togetherHeader)
	if len(v) == 0 {
		return uuid.Nil, nil
	}
	one, other, _ := strings.Cut(v[0], "/")
	a, e1 := uuid.Parse(one)
	b, e2 := uuid.Parse(other)
	switch {
	case len(v) > 1 || e1 != nil || e2 != nil || a == b:
	case a == matter:
		return b, nil
	case b == matter:
		return a, nil
	}
	return uuid.Nil, errors.New("usage: the two matters do not fit the call")
}

// Carry keeps the work an incoming call names for the model calls it makes in
// turn, as when search turns an agent's query into numbers.
func Carry(ctx context.Context) context.Context {
	if w := WorkFrom(ctx); w != "" {
		ctx = context.WithValue(ctx, workKey{}, w)
	}
	md, _ := metadata.FromIncomingContext(ctx)
	if t := md.Get(togetherHeader); len(t) > 0 {
		ctx = context.WithValue(ctx, togetherKey{}, strings.Join(t, "/"))
	}
	return ctx
}

// DialWork sends only the work's name, and whether it reads two matters, to a service such as search that makes
// model calls for its callers.
func DialWork() []grpc.DialOption {
	send := func(ctx context.Context) context.Context {
		ctx = sendTogether(ctx)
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
	ctx = sendTogether(ctx)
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
