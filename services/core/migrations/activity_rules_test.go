package migrations_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/usage"
)

// Usage reports, the monthly limit and the log of what people open run in Go
// now. Whatever core sends, these rules hold.
func TestUsageAndTheLogOfUseKeepTheirRules(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	f := w.asha.FirmID()

	// A report counts once, and an entry for someone of another firm is left out.
	report := uuid.New()
	entries, _ := json.Marshal([]map[string]any{
		{"at": time.Now().Unix(), "firm": f, "person": w.asha.PersonID(), "matter": w.matter, "job": "drafting", "model": "m", "calls": 1, "input": 10, "output": 5, "cached": 0},
		{"at": time.Now().Unix(), "firm": f, "person": w.outsider.PersonID(), "matter": w.matter, "job": "drafting", "model": "m", "calls": 1, "input": 1000, "output": 0, "cached": 0},
	})
	record := func() error {
		return w.db.BeforeSignIn(ctx, func(tx pgx.Tx) error { return usage.Record(ctx, tx, report, entries) })
	}
	w.must(record())
	w.must(record())
	var tokens int
	w.must(w.admin.QueryRow(ctx, "SELECT coalesce(sum(input_tokens + output_tokens), 0) FROM core.usage WHERE firm_id = $1", f).Scan(&tokens))
	if tokens != 15 {
		t.Errorf("the firm used %d tokens, want 15: once, and only its own people", tokens)
	}
	for name, q := range map[string]string{
		"read people's names":   "SELECT email FROM core.people",
		"read the activity log": "SELECT count(*) FROM core.activity",
		"change a firm's limit": "UPDATE core.firms SET monthly_tokens = NULL",
		"delete usage":          "DELETE FROM core.usage",
		"read a matter":         "SELECT name FROM core.matters",
	} {
		err := w.db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE core_usage"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, q)
			return err
		})
		if err == nil {
			t.Errorf("core_usage could %s", name)
		}
	}

	// The limit: a lawyer learns only whether their own firm is over it.
	w.setupSQL("UPDATE core.firms SET monthly_tokens = 15 WHERE id = $1", f)
	if err := w.db.Read(ctx, w.asha, func(tx pgx.Tx) error { return usage.Check(ctx, tx) }); rpcerr.Of(err) != rpcerr.OverLimit {
		t.Errorf("at the limit: %v", err)
	}
	if n := w.count(w.asha, "month_use"); n != 1 {
		t.Errorf("a lawyer sees %d firms' totals", n)
	}
	if n := w.count(w.outsider, "month_use WHERE used > 0"); n != 0 {
		t.Error("another firm sees this firm's use")
	}

	// The log of use: only someone on the matter, and once within the hour.
	use := func(s authz.AccessScope) error {
		return w.db.Write(ctx, s, func(tx pgx.Tx) error { return activity.Use(ctx, tx, &w.matter, "matter.opened", nil) })
	}
	w.must(use(w.asha))
	w.must(use(w.asha))
	if n := w.count(w.asha, "activity WHERE action = 'matter.opened'"); n != 1 {
		t.Errorf("opening the matter twice in an hour logged %d entries", n)
	}
	if err := use(w.bilal); !rpcerr.Hidden(err) {
		t.Errorf("someone not on the matter logged opening it: %v", err)
	}
	// A person reads only their own entries of the last hour, which is all Use needs.
	w.setupSQL("INSERT INTO core.activity (firm_id, person_id, matter_id, action, at) VALUES ($1, $2, $3, 'matter.opened', now() - interval '2 hours')", f, w.asha.PersonID(), w.matter)
	var mine int
	w.must(w.admin.QueryRow(ctx, "SELECT count(*) FROM core.activity WHERE person_id = $1 AND at > now() - interval '1 hour'", w.asha.PersonID()).Scan(&mine))
	if n := w.count(w.asha, "activity"); n != mine || mine < 2 {
		t.Errorf("a lawyer reads %d entries of the log, want only their own %d of the last hour", n, mine)
	}
	if n := w.count(w.bilal, "activity"); n != 0 {
		t.Errorf("a colleague reads %d of someone else's entries", n)
	}
}
