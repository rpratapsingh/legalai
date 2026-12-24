package job

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Stop stops the work of someone who may no longer edit the matter: each step is
// an UPDATE that sets a state to stopped, given the work's ID as $1. Nobody is
// signed in then, and the person's rights no longer reach the matter, so it runs
// as agents_stop, a role that sees only IDs and states and changes only a state.
// The database refuses any other change and writes the note and the time
// itself (agents.keep_stop_only). This used to be the agents.abandon functions.
func Stop(ctx context.Context, tx pgx.Tx, id any, steps ...string) error {
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE agents_stop`); err != nil {
		return err
	}
	for _, q := range steps {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}
