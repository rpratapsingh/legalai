package work_test

import (
	"context"
	"crypto/ed25519"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/services/core/internal/work"
)

// A service that acts as a person must be named in the guard. One left out never
// learns who is asking, so every call of it fails.
func TestGuardAsksWhoIsCalling(t *testing.T) {
	key, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	guard := work.Guard(key)
	for service, asks := range map[string]bool{
		pb.MatterService_ServiceDesc.ServiceName:     true,
		pb.LibraryService_ServiceDesc.ServiceName:    true,
		pb.ActivityService_ServiceDesc.ServiceName:   true,
		pb.DecisionService_ServiceDesc.ServiceName:   true,
		pb.PreferenceService_ServiceDesc.ServiceName: true,
		pb.OutsideService_ServiceDesc.ServiceName:    true,
		pb.WorkService_ServiceDesc.ServiceName:       false,
		pb.FileJobService_ServiceDesc.ServiceName:    false,
	} {
		reached := false
		_, err := guard(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/" + service + "/Any"}, func(context.Context, any) (any, error) {
			reached = true
			return nil, nil
		})
		if reached == asks || asks && status.Code(err) != codes.Unauthenticated {
			t.Errorf("%s: reached %v without an identity, error %v", service, reached, err)
		}
	}
}
