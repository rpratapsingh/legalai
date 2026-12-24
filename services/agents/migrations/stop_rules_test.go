package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

// Stopping the work of someone who lost access runs as agents_stop. It stops
// work in progress and does nothing else, whatever the agents service sends.
func TestStoppingWorkDoesNothingElse(t *testing.T) {
	ctx := context.Background()
	admin, app := testdb.NewWith(t, "app_agents", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "agents", Files: migrations.FS})
	db, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(ctx) })
	agents, err := pgx.Connect(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { agents.Close(ctx) })
	w := &world{t, db, uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	w.sql("INSERT INTO core.firms VALUES ($1,'F')", w.firm)
	w.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'a@f.test')", w.asha, w.firm)
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", w.client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", w.matter, w.firm, w.client)
	task, done := uuid.New(), uuid.New()
	for id, status := range map[uuid.UUID]string{task: "waiting", done: "answered"} {
		w.sql("INSERT INTO agents.tasks (id,firm_id,matter_id,thread_id,started_by,body,confirmed,recipe,recipe_version,status) VALUES ($1,$2,$3,$4,$5,'What does it say?',false,'r',1,$6)",
			id, w.firm, w.matter, uuid.New(), w.asha, status)
	}
	stop := "UPDATE agents.tasks SET status = 'stopped' WHERE id = $1 AND status IN ('working', 'waiting')"
	as := func(steps ...string) error {
		return pgx.BeginFunc(ctx, agents, func(tx pgx.Tx) error { return job.Stop(ctx, tx, task, steps...) })
	}
	if err := as(stop); err != nil {
		t.Fatal(err)
	}
	var status, problem string
	var ended bool
	if err := db.QueryRow(ctx, "SELECT status, problem, finished_at IS NOT NULL FROM agents.tasks WHERE id = $1", task).Scan(&status, &problem, &ended); err != nil {
		t.Fatal(err)
	}
	if status != "stopped" || problem != "The person who started this can no longer edit the matter." || !ended {
		t.Errorf("the task is %s, %q, ended %v", status, problem, ended)
	}

	for name, q := range map[string]string{
		"read what was asked":  "SELECT body FROM agents.tasks WHERE id = $1",
		"write its own note":   "UPDATE agents.tasks SET problem = 'anything' WHERE id = $1",
		"finish the task":      "UPDATE agents.tasks SET status = 'answered' WHERE id = $1",
		"stop finished work":   "UPDATE agents.tasks SET status = 'stopped' WHERE status = 'answered' AND id <> $1",
		"start the task again": "UPDATE agents.tasks SET status = 'working' WHERE id = $1",
		"delete the task":      "DELETE FROM agents.tasks WHERE id = $1",
		"read another table":   "SELECT count(*) FROM agents.drafts WHERE id = $1",
	} {
		if err := as(q); err == nil {
			t.Errorf("agents_stop could %s", name)
		}
	}
	if n := w.number("SELECT count(*) FROM agents.tasks WHERE id = $1 AND status = 'answered'", done); n != 1 {
		t.Error("finished work was changed")
	}
	// Outside that one transaction the agents service is itself again, with
	// nothing of agents_stop.
	var who string
	if err := agents.QueryRow(ctx, "SELECT current_user").Scan(&who); err != nil || who != "app_agents" {
		t.Errorf("after stopping, the service runs as %q: %v", who, err)
	}
	if _, err := agents.Exec(ctx, "UPDATE agents.tasks SET status = 'stopped' WHERE id = $1", done); err == nil {
		t.Error("the agents service changed work with no one signed in")
	}
}
