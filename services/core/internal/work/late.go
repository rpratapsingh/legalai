package work

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/tenantdb"
)

// WatchErasing keeps the number of overdue deletions up to date for the alert.
// When it cannot look, the time of the last look grows old, which is an alert too.
func WatchErasing(ctx context.Context, db *tenantdb.DB) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		var late int64
		look, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := db.BeforeSignIn(look, func(tx pgx.Tx) error { return tx.QueryRow(look, `SELECT core.late_deletions()`).Scan(&late) })
		cancel()
		if err == nil {
			telemetry.ErasingLate.Set(float64(late))
			telemetry.ErasingLooked.SetToCurrentTime()
		} else if ctx.Err() == nil {
			slog.WarnContext(ctx, "could not look for overdue deletions")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
