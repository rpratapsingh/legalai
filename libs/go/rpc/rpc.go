// Package rpc sets up calls between services. gRPC keeps one connection open, so
// without this every call from one copy would go to the same copy elsewhere.
package rpc

import (
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"

	"legalai.local/legalai/libs/go/telemetry"
)

// A copy that vanishes, with its machine or its network, says no goodbye. Without
// these checks a call to it would wait until its own time limit, or for good.
const (
	quiet  = 10 * time.Second // after this long without a word, ask whether it is there
	answer = 10 * time.Second // and give up on the connection after this long
)

// Dial connects to every copy of a service and takes turns between them.
func Dial(addr string, more ...grpc.DialOption) (*grpc.ClientConn, error) {
	return grpc.NewClient(addr, append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(telemetry.RPC{Client: true}),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig":[{"round_robin":{}}]}`),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: quiet, Timeout: answer, PermitWithoutStream: true}),
	}, more...)...)
}

// Patient is for a service that only reads and that a caller cannot do without: a
// call waits while its copies restart, and is sent again when one is lost, but
// never for longer than the limit. Do not use it for calls that change something.
func Patient(service string, limit time.Duration) grpc.DialOption {
	return grpc.WithDefaultServiceConfig(fmt.Sprintf(`{"loadBalancingConfig":[{"round_robin":{}}],"methodConfig":[{"name":[{"service":%q}],
		"waitForReady":true,"timeout":"%.3fs","retryPolicy":{"maxAttempts":4,"initialBackoff":"0.2s","maxBackoff":"2s","backoffMultiplier":2,"retryableStatusCodes":["UNAVAILABLE"]}}]}`, service, limit.Seconds()))
}

// NewServer asks callers to reconnect now and then. That is when they notice
// copies that were added. Calls in progress are allowed to finish.
func NewServer(more ...grpc.ServerOption) *grpc.Server {
	return grpc.NewServer(append([]grpc.ServerOption{
		grpc.StatsHandler(telemetry.RPC{}),
		grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionAge: 2 * time.Minute, MaxConnectionAgeGrace: 10 * time.Minute}),
		// Let callers ask as often as Dial does; the default closes on them.
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: quiet / 2, PermitWithoutStream: true}),
	}, more...)...)
}
