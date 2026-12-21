package authz

import (
	"context"
	"crypto/ed25519"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const metadataKey = "x-legalai-scope"

// Pass sends this identity with calls to another service. It is the original
// signed token, so the other service checks it for itself. It lasts a minute.
func Pass(ctx context.Context, s AccessScope) context.Context {
	return metadata.AppendToOutgoingContext(ctx, metadataKey, s.token)
}

// RequireGRPCExcept is RequireGRPC, apart from one service whose calls only name a
// piece of work that the database itself allows or refuses.
func RequireGRPCExcept(key ed25519.PublicKey, service string) grpc.UnaryServerInterceptor {
	need := RequireGRPC(key)
	return func(ctx context.Context, in any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if strings.HasPrefix(info.FullMethod, "/"+service+"/") {
			return next(ctx, in)
		}
		return need(ctx, in, info, next)
	}
}

// RequireGRPC refuses calls that carry no valid identity.
func RequireGRPC(key ed25519.PublicKey) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, in any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		v := md.Get(metadataKey)
		if len(v) != 1 {
			return nil, status.Error(codes.Unauthenticated, "no identity")
		}
		s, err := Verify(key, v[0])
		if err != nil {
			return nil, status.Error(codes.Unauthenticated, "the identity is not valid")
		}
		return next(context.WithValue(ctx, contextKey{}, s), in)
	}
}
