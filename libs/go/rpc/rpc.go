// Package rpc sets up calls between services. gRPC keeps one connection open, so
// without this every call from one copy would go to the same copy elsewhere.
package rpc

import (
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"

	"legalai.local/legalai/libs/go/telemetry"
)

// Dial connects to every copy of a service and takes turns between them.
func Dial(addr string, more ...grpc.DialOption) (*grpc.ClientConn, error) {
	return grpc.NewClient(addr, append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(telemetry.RPC{Client: true}),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig":[{"round_robin":{}}]}`),
	}, more...)...)
}

// NewServer asks callers to reconnect now and then. That is when they notice
// copies that were added. Calls in progress are allowed to finish.
func NewServer(more ...grpc.ServerOption) *grpc.Server {
	return grpc.NewServer(append([]grpc.ServerOption{
		grpc.StatsHandler(telemetry.RPC{}),
		grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionAge: 2 * time.Minute, MaxConnectionAgeGrace: 10 * time.Minute}),
	}, more...)...)
}
