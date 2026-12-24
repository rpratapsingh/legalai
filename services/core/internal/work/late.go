package work

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/telemetry"
)

// WatchErasing keeps the number of overdue deletions up to date for the alert.
// When it cannot look, the time of the last look grows old, which is an alert too.
func WatchErasing(ctx context.Context, db *firmdb.DB) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		look, cancel := context.WithTimeout(ctx, 10*time.Second)
		late, err := Late(look, db)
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

// Late counts the deletions overdue by more than a day that no legal hold keeps.
func Late(ctx context.Context, db *firmdb.DB) (late int64, err error) {
	err = db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE core_erase`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.deletions d WHERE d.state IN ('trash', 'erasing') AND d.erase_after < now() - interval '1 day'
			AND (d.state = 'erasing' OR NOT core.held(d.firm_id, d.client_id, d.matter_id))`).Scan(&late)
	})
	return late, err
}
