package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
)

const embedBatch = 32

// ErrRunning means another copy is embedding this index. Two would do the same
// work twice, at half the speed.
var ErrRunning = errors.New("library: this index is already being embedded")

// Embed adds a vector to every passage that has none. It can be stopped and
// started again at any point, because finished passages are skipped.
func (l *Library) Embed(ctx context.Context, models pb.ModelGatewayServiceClient, progress func(done, left int)) error {
	// The lock belongs to this connection, so it is freed even if the job is killed.
	c, err := l.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	defer c.Release()
	var mine bool
	if err := c.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, "embed "+l.Index).Scan(&mine); err != nil {
		return err
	}
	if !mine {
		return ErrRunning
	}
	defer func() {
		_, _ = c.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext($1))`, "embed "+l.Index)
	}()
	for done := 0; ; {
		var found struct {
			Hits struct {
				Total struct{ Value int }
				Hits  []struct {
					ID     string `json:"_id"`
					Source struct {
						Body string `json:"body"`
					} `json:"_source"`
				}
			}
		}
		if err := l.Search.Do(ctx, http.MethodPost, "/"+l.Index+"/_search", map[string]any{
			"size": embedBatch, "_source": []string{"body"}, "track_total_hits": true,
			"query": map[string]any{"bool": map[string]any{"must_not": map[string]any{"exists": map[string]any{"field": "vector"}}}},
		}, &found); err != nil {
			return err
		}
		hits := found.Hits.Hits
		if len(hits) == 0 {
			return nil
		}
		texts := make([]string, len(hits))
		for i, h := range hits {
			if texts[i] = h.Source.Body; texts[i] == "" {
				return fmt.Errorf("library: passage %s has no text to embed", h.ID)
			}
		}
		r, err := models.Embed(ctx, &pb.EmbedRequest{Job: "embedding", Texts: texts, Bulk: true})
		if err != nil {
			return err
		}
		if len(r.Vectors) != len(hits) {
			return fmt.Errorf("library: %d vectors for %d passages", len(r.Vectors), len(hits))
		}
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		for i, h := range hits {
			_ = e.Encode(map[string]any{"update": map[string]any{"_index": l.Index, "_id": h.ID}})
			if err := e.Encode(map[string]any{"doc": map[string]any{"vector": r.Vectors[i].Values, "embedding_model": r.Model}}); err != nil {
				return err
			}
		}
		if err := l.Search.Bulk(ctx, b.Bytes()); err != nil {
			return err
		}
		if err := l.Search.Do(ctx, http.MethodPost, "/"+l.Index+"/_refresh", nil, nil); err != nil {
			return err
		}
		done += len(hits)
		progress(done, found.Hits.Total.Value-len(hits))
	}
}
