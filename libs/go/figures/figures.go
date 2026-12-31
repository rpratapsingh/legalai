// Package figures asks the model gateway what pieces of work took, for the admin's
// Technical page. It holds figures only, never a word of a matter.
package figures

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/authz"
)

// Page is how many questions or tasks one page shows.
const Page = 50

// Of gives the stages of each piece of work, by its name, such as "question:<id>". The
// page is most needed when something is broken, so without an answer it says false and
// the rest is still shown.
func Of(ctx context.Context, gateway pb.RecordServiceClient, works []string) (map[string][]*pb.WorkStage, bool) {
	out := map[string][]*pb.WorkStage{}
	if len(works) == 0 {
		return out, true
	}
	ctx, cancel := context.WithTimeout(authz.Pass(ctx, authz.From(ctx)), 5*time.Second)
	defer cancel()
	got, err := gateway.SumWork(ctx, &pb.SumWorkRequest{Works: works})
	if err != nil {
		if status.Code(err) != codes.Canceled {
			slog.WarnContext(ctx, "the figures of model calls are missing", "code", status.Code(err).String())
		}
		return out, false
	}
	for _, s := range got.Stages {
		out[s.Work] = append(out[s.Work], s)
	}
	return out, true
}
