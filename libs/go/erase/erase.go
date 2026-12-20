// Package erase holds what the services share when a deleted file or matter is
// erased.
package erase

import (
	"context"

	spb "legalai.local/legalai/contracts/gen/go/searchv1"
)

const batch = 5000

// Passages lists the passages a deletion covers. A service that only stores their
// IDs needs the list to find what it took from them. It is empty when nothing is due.
func Passages(ctx context.Context, files spb.SearchEraseServiceClient, deletion string) ([]string, error) {
	all, after := []string{}, ""
	for {
		r, err := files.ListErasing(ctx, &spb.ListErasingRequest{DeletionId: deletion, After: after, Limit: batch})
		if err != nil {
			return nil, err
		}
		all = append(all, r.PassageIds...)
		if len(r.PassageIds) < batch {
			return all, nil
		}
		after = r.PassageIds[batch-1]
	}
}
