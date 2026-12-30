package rpc

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/resolver/manual"
	"google.golang.org/grpc/status"
)

func TestCallsAreSpreadOverCopies(t *testing.T) {
	served := make(chan int, 100)
	var copies []resolver.Address
	for i := range 2 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		s := NewServer(grpc.UnaryInterceptor(func(ctx context.Context, in any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			served <- i
			return next(ctx, in)
		}))
		healthpb.RegisterHealthServer(s, health.NewServer())
		go func() { _ = s.Serve(l) }()
		t.Cleanup(s.Stop)
		copies = append(copies, resolver.Address{Addr: l.Addr().String()})
	}
	r := manual.NewBuilderWithScheme("test")
	r.InitialState(resolver.State{Addresses: copies})
	c, err := Dial("test:///service", grpc.WithResolvers(r))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seen := map[int]bool{}
	for len(seen) < 2 {
		if _, err := healthpb.NewHealthClient(c).Check(ctx, &healthpb.HealthCheckRequest{}); err != nil {
			t.Fatalf("only %d of 2 copies got calls: %v", len(seen), err)
		}
		seen[<-served] = true
	}
}

// wire passes bytes on to a server until it is cut. Then it stays open and says
// nothing more, as a machine does that has lost its power.
type wire struct {
	net.Listener
	to  string
	cut atomic.Bool
}

func (w *wire) carry() {
	for {
		in, err := w.Accept()
		if err != nil {
			return
		}
		if w.cut.Load() {
			continue // never answered, never closed
		}
		out, err := net.Dial("tcp", w.to)
		if err != nil {
			return
		}
		for _, pair := range [][2]net.Conn{{in, out}, {out, in}} {
			go func() {
				buf := make([]byte, 4096)
				for {
					n, err := pair[0].Read(buf)
					if err != nil {
						return
					}
					if !w.cut.Load() {
						_, _ = pair[1].Write(buf[:n])
					}
				}
			}()
		}
	}
}

func TestACopyThatVanishesDoesNotHoldACall(t *testing.T) {
	t.Parallel()
	listen := func() net.Listener {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := listen()
	s := NewServer()
	healthpb.RegisterHealthServer(s, health.NewServer())
	go func() { _ = s.Serve(l) }()
	t.Cleanup(s.Stop)
	lost := &wire{Listener: listen(), to: l.Addr().String()}
	t.Cleanup(func() { _ = lost.Close() })
	go lost.carry()

	dial := func(more ...grpc.DialOption) (healthpb.HealthClient, *manual.Resolver) {
		r := manual.NewBuilderWithScheme("test")
		r.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: lost.Addr().String()}}})
		c, err := Dial("test:///service", append(more, grpc.WithResolvers(r))...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return healthpb.NewHealthClient(c), r
	}
	plain, _ := dial()
	patient, names := dial(Patient(healthpb.Health_ServiceDesc.ServiceName, time.Minute))
	for _, c := range []healthpb.HealthClient{plain, patient} {
		if _, err := c.Check(t.Context(), &healthpb.HealthCheckRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	lost.cut.Store(true)
	time.AfterFunc(2*time.Second, func() { // its replacement has another address
		names.UpdateState(resolver.State{Addresses: []resolver.Address{{Addr: lost.Addr().String()}, {Addr: l.Addr().String()}}})
	})
	ctx, cancel := context.WithTimeout(t.Context(), quiet+answer+10*time.Second)
	defer cancel()
	failed := make(chan error, 1)
	go func() {
		_, err := plain.Check(ctx, &healthpb.HealthCheckRequest{})
		failed <- err
	}()
	if _, err := patient.Check(ctx, &healthpb.HealthCheckRequest{}); err != nil {
		t.Errorf("a patient call did not reach the replacement: %v", err)
	}
	if err := <-failed; status.Code(err) != codes.Unavailable {
		t.Errorf("a plain call was held instead of told: %v", err)
	}
}
