// Package activity writes the firm's activity log from Go, in the same
// transaction as the change it records. Core's role may only add rows to the
// log, and only as the person asking: the database refuses anything else.
//
// An entry holds IDs, counts and fixed words, never words from a matter, so the
// log can be shown to an admin who may not read matters. Note refuses any other
// kind of value.
package activity

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
)

// Word is a fixed word chosen by our code, such as the kind of work started.
// Never a name, a title or text from a matter.
type Word string

// Note adds one entry for the person asking. matter is nil for firm-wide changes.
func Note(ctx context.Context, tx pgx.Tx, matter *uuid.UUID, action string, detail map[string]any) error {
	for k, v := range detail {
		switch v.(type) {
		case nil, uuid.UUID, *uuid.UUID, int, int64, *int64, bool, Word:
		default:
			return fmt.Errorf("activity: %s holds a %T; only IDs, counts and fixed words may be logged", k, v)
		}
	}
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO core.activity (firm_id, person_id, matter_id, action, detail) VALUES (core.my_firm(), core.me(), $1, $2, $3)`,
		matter, action, raw)
	return err
}

// uses are what Use logs: opening a matter, its log, a source, a model call's
// record, asking a question and searching the files.
var uses = map[string]bool{"matter.opened": true, "question.asked": true, "source.opened": true, "files.searched": true, "activity.opened": true, "model_call.opened": true}

// Use logs that the person opened or asked something. They must be on the
// matter; the firm's own log, opened with no matter, is for admins, and a
// question of law may belong to no matter. Something opened again within the hour
// is logged once.
func Use(ctx context.Context, tx pgx.Tx, matter *uuid.UUID, action string, item *uuid.UUID) error {
	if !uses[action] {
		return rpcerr.ErrNotFound
	}
	var ok bool
	var err error
	if action == "activity.opened" && matter == nil {
		err = tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&ok)
	} else if action == "question.asked" && matter == nil {
		err = tx.QueryRow(ctx, `SELECT core.is_member()`).Scan(&ok)
	} else {
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = $1)`, matter).Scan(&ok)
	}
	if err != nil {
		return err
	}
	if !ok {
		return rpcerr.ErrNotFound
	}
	detail := map[string]any{}
	if item != nil {
		detail["item"] = *item
	}
	if strings.HasSuffix(action, ".opened") {
		raw, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		var again bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.activity WHERE firm_id = core.my_firm() AND person_id = core.me() AND action = $1
			AND at > now() - interval '1 hour' AND matter_id IS NOT DISTINCT FROM $2 AND detail = $3::jsonb)`, action, matter, raw).Scan(&again); err != nil || again {
			return err
		}
	}
	return Note(ctx, tx, matter, action, detail)
}

var decidedOn = map[string]bool{"date": true, "time_limit": true, "date_check": true, "problem": true, "cell": true, "rule": true, "edit": true, "draft": true, "section": true, "paragraph": true, "fact": true, "written_document": true, "relation": true}

var how = regexp.MustCompile(`^[a-z_]{1,20}$`)

// Decision logs what a lawyer did with the AI's work: the kind of item, the
// item, and a fixed word for what was decided. Only an owner or editor of the
// matter decides.
func Decision(ctx context.Context, tx pgx.Tx, matter uuid.UUID, on string, item uuid.UUID, decided string, in *uuid.UUID) error {
	if !decidedOn[on] || !how.MatchString(decided) || item == uuid.Nil {
		return rpcerr.ErrNotFound
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = $1 AND role IN ('owner', 'editor'))`,
		matter).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return rpcerr.ErrNotFound
	}
	detail := map[string]any{"on": Word(on), "item": item, "how": Word(decided)}
	if in != nil {
		detail["of"] = *in
	}
	return Note(ctx, tx, &matter, "decision.made", detail)
}
