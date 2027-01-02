package erasing

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
)

// Tables are the agents' tables of a matter, children before parents. All of
// them go with the matter. A test fails when a table with a matter_id is
// missing here.
var Tables = []string{"contract_decisions", "contract_edits", "contract_quotes", "contract_rules", "contract_runs", "contract_reviews",
	"draft_edits", "draft_paragraphs", "draft_runs", "draft_sections", "draft_files", "drafts",
	"cell_edits", "cell_points", "table_cells", "table_rows", "table_columns", "table_fills", "tables",
	"date_checks", "dates", "time_limits", "statements", "problem_files", "problem_runs", "problems",
	"parts", "chronology_runs", "part_points", "part_versions", "task_parts", "steps", "task_passages", "turns", "events", "written_versions", "written_documents", "tasks", "facts_left_out", "facts", "briefs", "added_dates",
	"file_relations", "mentions", "relation_files", "relation_runs"}

// eraseAgents erases, or counts, what the agents keep of a deleted matter or
// file. It runs as agents_erase (see firmdb.Erase). agents.scrub, which blanks
// the words of an erased file inside saved sources, is a database function.
func eraseAgents(ctx context.Context, tx pgx.Tx, what firmdb.Erased, passages []string, countOnly bool) (int64, error) {
	var n int64
	if what.File == nil {
		for _, t := range Tables {
			q := `DELETE FROM agents.` + pgx.Identifier{t}.Sanitize() + ` WHERE firm_id = $1 AND matter_id = $2`
			if countOnly {
				var one int64
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM agents.`+pgx.Identifier{t}.Sanitize()+` WHERE firm_id = $1 AND matter_id = $2`, what.Firm, what.Matter).Scan(&one); err != nil {
					return 0, err
				}
				n += one
				continue
			}
			done, err := tx.Exec(ctx, q, what.Firm, what.Matter)
			if err != nil {
				return 0, err
			}
			n += done.RowsAffected()
		}
		return n, nil
	}
	file := what.File.String()
	// The tasks that read the file.
	var readIt []string
	if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(DISTINCT x.task_id::text), '{}') FROM (
		SELECT task_id FROM agents.task_passages WHERE firm_id = $1 AND matter_id = $2 AND kind = 'file' AND passage_id::text = ANY ($4) AND body <> '(erased)'
		UNION SELECT task_id FROM agents.task_parts WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3) x`, what.Firm, what.Matter, *what.File, passages).Scan(&readIt); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(ctx, `SELECT cardinality($5::text[])
		+ (SELECT count(*) FROM agents.dates WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.time_limits WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.parts WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.problem_files WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.table_rows WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.problems WHERE firm_id = $1 AND matter_id = $2 AND (answered_by = $3 OR sources <> agents.scrub(sources, $6, $4)))
		+ (SELECT count(*) FROM agents.contract_reviews WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.draft_files WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.draft_paragraphs WHERE firm_id = $1 AND matter_id = $2 AND sources <> agents.scrub(sources, $6, $4))
		+ (SELECT count(*) FROM agents.facts WHERE firm_id = $1 AND matter_id = $2 AND sources <> agents.scrub(sources, $6, $4))
		+ (SELECT count(*) FROM agents.mentions WHERE firm_id = $1 AND matter_id = $2 AND (file_id = $3 OR picked = $3))
		+ (SELECT count(*) FROM agents.relation_files WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)
		+ (SELECT count(*) FROM agents.file_relations WHERE firm_id = $1 AND matter_id = $2 AND $3 IN (from_file, to_file))
		+ (SELECT count(*) FROM agents.briefs WHERE firm_id = $1 AND matter_id = $2 AND paragraphs <> agents.scrub(paragraphs, $6, $4))
		+ (SELECT count(*) FROM agents.written_versions WHERE firm_id = $1 AND matter_id = $2 AND blocks <> agents.scrub(blocks, $6, $4))`,
		what.Firm, what.Matter, *what.File, passages, readIt, file).Scan(&n); err != nil {
		return 0, err
	}
	if countOnly {
		return n, nil
	}
	firm, matter, fileID := what.Firm, what.Matter, *what.File
	type step struct {
		q string
		a []any
	}
	ofFile := []any{firm, matter, fileID}
	scrub := []any{firm, matter, file, passages}
	steps := []step{
		// First nobody writes any more: the tasks that read it are stopped, and a save of a
		// document that is under way is waited for. The steps below then see all there is.
		{`UPDATE agents.tasks SET status = 'stopped' WHERE id::text = ANY ($1) AND status IN ('working', 'waiting')`, []any{readIt}},
		{`SELECT 1 FROM agents.written_documents WHERE firm_id = $1 AND matter_id = $2 FOR UPDATE`, []any{firm, matter}},
		// A review says nothing without its contract, and repeats its words throughout.
		{`DELETE FROM agents.contract_decisions WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)`, ofFile},
		{`DELETE FROM agents.contract_edits WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)`, ofFile},
		{`DELETE FROM agents.contract_quotes WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)`, ofFile},
		{`DELETE FROM agents.contract_rules WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)`, ofFile},
		{`DELETE FROM agents.contract_runs WHERE review_id IN (SELECT id FROM agents.contract_reviews WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3)`, ofFile},
		{`DELETE FROM agents.contract_reviews WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		// What rested on the file stays in the draft, but must be checked again.
		{`UPDATE agents.draft_paragraphs SET sources = agents.scrub(sources, $3, $4), kind = CASE kind WHEN 'sourced' THEN 'check' ELSE kind END,
			confirmed_by = NULL, confirmed_at = NULL, note = 'A file this rests on was erased.'
			WHERE firm_id = $1 AND matter_id = $2 AND sources <> agents.scrub(sources, $3, $4)`, scrub},
		// The same for a document written without a template, in every version of it. It is
		// counted and opened again first, while the blocks can still be told apart.
		{`UPDATE agents.written_documents d SET ready_by = NULL, ready_at = NULL, open = (SELECT count(*) FROM jsonb_array_elements(v.blocks) b
				WHERE b <> agents.scrub(b, $3, $4) OR b->>'state' = 'check' AND NOT (b->>'confirmed')::boolean)
			FROM agents.written_versions v WHERE v.document_id = d.id AND v.number = d.version AND d.firm_id = $1 AND d.matter_id = $2 AND v.blocks <> agents.scrub(v.blocks, $3, $4)`, scrub},
		{`UPDATE agents.written_versions SET blocks = (SELECT jsonb_agg(CASE WHEN b <> agents.scrub(b, $3, $4)
				THEN agents.scrub(b, $3, $4) || '{"state": "check", "confirmed": false, "note": "A file this rests on was erased."}' ELSE b END ORDER BY n) FROM jsonb_array_elements(blocks) WITH ORDINALITY x(b, n))
			WHERE firm_id = $1 AND matter_id = $2 AND blocks <> agents.scrub(blocks, $3, $4)`, scrub},
		{`DELETE FROM agents.draft_files WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		// A fact repeats what the file says, so it goes with the file.
		{`DELETE FROM agents.facts WHERE firm_id = $1 AND matter_id = $2 AND sources <> agents.scrub(sources, $3, $4)`, scrub},
		// A case summary is read as a whole, so one that quotes the file goes.
		{`DELETE FROM agents.briefs WHERE firm_id = $1 AND matter_id = $2 AND paragraphs <> agents.scrub(paragraphs, $3, $4)`, scrub},
		{`DELETE FROM agents.date_checks WHERE firm_id = $1 AND matter_id = $2 AND (date_id IN (SELECT id FROM agents.dates WHERE file_id = $3) OR time_limit_id IN (SELECT id FROM agents.time_limits WHERE file_id = $3))`, ofFile},
		{`DELETE FROM agents.dates WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`DELETE FROM agents.time_limits WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`DELETE FROM agents.parts WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`DELETE FROM agents.statements WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`DELETE FROM agents.problem_files WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		// What it says of itself and of other papers, and how it belongs to them. Words in
		// another file that named it stay, and look for a file again.
		{`DELETE FROM agents.file_relations WHERE firm_id = $1 AND matter_id = $2 AND $3 IN (from_file, to_file)`, ofFile},
		{`DELETE FROM agents.mentions WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`UPDATE agents.mentions SET picked = NULL, tried = '' WHERE firm_id = $1 AND matter_id = $2 AND picked = $3`, ofFile},
		{`DELETE FROM agents.relation_files WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		// A paper it was given for is missing again.
		{`UPDATE agents.problems SET answered_by = NULL WHERE firm_id = $1 AND matter_id = $2 AND answered_by = $3`, ofFile},
		{`UPDATE agents.problems SET sources = agents.scrub(sources, $3, $4) WHERE firm_id = $1 AND matter_id = $2 AND sources <> agents.scrub(sources, $3, $4)`, scrub},
		{`DELETE FROM agents.cell_edits WHERE firm_id = $1 AND matter_id = $2 AND cell_id IN (SELECT id FROM agents.table_cells WHERE file_id = $3)`, ofFile},
		{`DELETE FROM agents.cell_points WHERE firm_id = $1 AND matter_id = $2 AND cell_id IN (SELECT id FROM agents.table_cells WHERE file_id = $3)`, ofFile},
		{`DELETE FROM agents.table_cells WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`DELETE FROM agents.table_rows WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`DELETE FROM agents.part_points WHERE firm_id = $1 AND matter_id = $2 AND version_id IN (SELECT v.id FROM agents.part_versions v JOIN agents.task_parts p ON p.id = v.part_id WHERE p.file_id = $3)`, ofFile},
		{`DELETE FROM agents.part_versions WHERE firm_id = $1 AND matter_id = $2 AND part_id IN (SELECT id FROM agents.task_parts WHERE file_id = $3)`, ofFile},
		{`DELETE FROM agents.task_parts WHERE firm_id = $1 AND matter_id = $2 AND file_id = $3`, ofFile},
		{`UPDATE agents.part_points SET sources = agents.scrub(sources, $3, $4) WHERE firm_id = $1 AND matter_id = $2 AND sources <> agents.scrub(sources, $3, $4)`, scrub},
		// What the tasks that read it kept of its words, blanked.
		{`DELETE FROM agents.turns WHERE task_id::text = ANY ($1)`, []any{readIt}},
		{`UPDATE agents.steps SET result = '', input = '{}' WHERE task_id::text = ANY ($1)`, []any{readIt}},
		// A list of the matter's files says what each is about, also in a task that never read it.
		{`UPDATE agents.steps SET result = '' WHERE firm_id = $1 AND matter_id = $2 AND tool = 'list_files'`, []any{firm, matter}},
		{`DELETE FROM agents.events WHERE task_id::text = ANY ($1) AND kind NOT IN ('message', 'paragraph', 'counterpoint', 'written_document')`, []any{readIt}},
		{`UPDATE agents.events SET data = agents.scrub(data, $2, $3) WHERE task_id::text = ANY ($1)`, []any{readIt, file, passages}},
		{`UPDATE agents.task_passages SET body = '(erased)', title = 'Erased file' WHERE firm_id = $1 AND matter_id = $2 AND passage_id::text = ANY ($3)`, []any{firm, matter, passages}},
	}
	for _, st := range steps {
		if _, err := tx.Exec(ctx, st.q, st.a...); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// Agents erases, or counts, the agents' part of a deletion that is being
// erased, as agents_erase. It finds nothing for any other deletion.
func Agents(ctx context.Context, db firmdb.Beginner, deletion uuid.UUID, passages []string, countOnly bool) (n int64, err error) {
	_, err = firmdb.Erase(ctx, db, "agents_erase", deletion, func(tx pgx.Tx, e firmdb.Erased) error {
		n, err = eraseAgents(ctx, tx, e, passages, countOnly)
		return err
	})
	return n, err
}
