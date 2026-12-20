package osearch

import (
	"context"
	"net/http"
	"slices"
	"strings"
)

// Hit is one result. Lift is a small extra weight, 0 for none. Score is the
// engine's own, and compares only with scores from the same kind of query.
type Hit struct {
	ID    string
	Lift  float64
	Score float64
}

// Merge adds 1/(60+rank) from each list, so a passage found by more than one
// method leads. It needs no scores, which differ between methods.
func Merge(limit int, lists ...[]Hit) []string {
	score, order := map[string]float64{}, []string{}
	for _, list := range lists {
		for rank, h := range list {
			if _, seen := score[h.ID]; !seen {
				order = append(order, h.ID)
			}
			score[h.ID] += (1 + h.Lift) / float64(60+rank+1)
		}
	}
	slices.SortStableFunc(order, func(a, b string) int {
		switch {
		case score[a] > score[b]:
			return -1
		case score[a] < score[b]:
			return 1
		}
		return strings.Compare(a, b)
	})
	return order[:min(limit, len(order))]
}

// Find runs one query and returns the IDs in order.
func (c *Client) Find(ctx context.Context, index string, size int, query map[string]any) ([]Hit, error) {
	var r struct {
		Hits struct {
			Hits []struct {
				ID    string  `json:"_id"`
				Score float64 `json:"_score"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := c.Do(ctx, http.MethodPost, "/"+index+"/_search", map[string]any{"size": size, "_source": false, "query": query}, &r); err != nil {
		return nil, err
	}
	out := make([]Hit, len(r.Hits.Hits))
	for i, h := range r.Hits.Hits {
		out[i] = Hit{ID: h.ID, Score: h.Score}
	}
	return out, nil
}
