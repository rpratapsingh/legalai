package main

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/corpus/internal/library"
	"legalai.local/legalai/services/corpus/migrations"
)

// The committed mapping loads, every row starts unreviewed, and it agrees with
// the test set.
func TestCriminalCodeCommands(t *testing.T) {
	ctx := context.Background()
	admin, app := testdb.New(t, "app_corpus", migrations.FS)
	t.Setenv("CORPUS_DB_URL", app)
	t.Chdir("../../../..")
	do := func(args ...string) {
		t.Helper()
		if err := run(ctx, args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	do("load-codes", "services/corpus/codes")
	do("score-codes")
	db, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	var reviewed, uncovered int
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM corpus.provision_mappings WHERE review<>'open') + (SELECT count(*) FROM corpus.code_changes WHERE review<>'open'),
		(SELECT count(*) FROM (SELECT code, number FROM corpus.provisions EXCEPT SELECT p.code, p.number FROM corpus.provisions p JOIN corpus.provision_mappings m ON p.id IN (m.old_id, m.new_id)) x)`).Scan(&reviewed, &uncovered); err != nil {
		t.Fatal(err)
	}
	if reviewed != 0 || uncovered != 0 {
		t.Errorf("%d rows are marked reviewed and %d sections have no row", reviewed, uncovered)
	}
	var one string
	if err := db.QueryRow(ctx, `SELECT id FROM corpus.provision_mappings LIMIT 1`).Scan(&one); err != nil {
		t.Fatal(err)
	}
	if err := withLibrary(ctx, func(l *library.Library) error {
		return l.DecideCode(ctx, uuid.MustParse(one), "confirmed", "", "A Lawyer")
	}); err != nil {
		t.Fatal(err)
	}
	do("load-codes", "services/corpus/codes")
	var by string
	if err := db.QueryRow(ctx, `SELECT reviewed_by FROM corpus.provision_mappings WHERE id=$1`, one).Scan(&by); err != nil || by != "A Lawyer" {
		t.Errorf("%q %v", by, err)
	}
}
