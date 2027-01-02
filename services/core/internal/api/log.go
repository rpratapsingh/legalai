package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"legalai.local/legalai/libs/go/office"
	"legalai.local/legalai/services/core/internal/activity"
)

// India has one time zone and no summer time.
var india = time.FixedZone("IST", 5*3600+1800)

const (
	logPage = 50
	logMost = 20000 // entries in one Excel file
)

var logKinds = map[ActivityKind][]string{
	ActivitySignin:    {"session"},
	ActivityUse:       {"matter.opened", "matter.read_with", "question", "source", "files", "work", "record", "outside"},
	ActivityFiles:     {"file", "folder"},
	ActivityAccess:    {"matter.created", "matter.edited", "matter.kept_inside", "matter.not_kept_inside", "firm", "client", "member", "group", "owner", "wall", "person", "sync", "usage", "account"},
	ActivityDeletions: {"deletion", "hold"},
	ActivityExports:   {"file", "log"},
	ActivityLibrary:   {"library"},
	ActivityDecisions: {"decision", "reading"},
}

type logFilter struct {
	matter, person *uuid.UUID
	kind           *ActivityKind
	from, to       *openapi_types.Date
	before         *int64
	owner          bool // the log of one matter, for its owner
}

// readLog asks the database, which decides what this person may see.
func (s *server) readLog(ctx context.Context, filter logFilter, limit int, first string) (out []ActivityEntry, err error) {
	var kinds []string
	if filter.kind != nil {
		if kinds = logKinds[*filter.kind]; kinds == nil {
			return nil, errInvalid
		}
	}
	day := func(d *openapi_types.Date, add int) *time.Time {
		if d == nil {
			return nil
		}
		t := time.Date(d.Year(), d.Month(), d.Day()+add, 0, 0, 0, 0, india)
		return &t
	}
	if filter.owner && filter.matter != nil {
		if err := s.opens(ctx, *filter.matter); err != nil {
			return nil, err
		}
	}
	err = s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, at, who, action, coalesce(matter,''), coalesce(client,''), restricted, coalesce(about,''), detail FROM core.read_log($1,$2,$3,$4,$5,$6,$7,$8)`,
			filter.owner, filter.matter, filter.person, kinds, day(filter.from, 0), day(filter.to, 1), filter.before, limit)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (e ActivityEntry, err error) {
			var action, about string
			var d logDetail
			if err := row.Scan(&e.Id, &e.At, &e.Who, &action, &e.Matter, &e.Client, &e.Restricted, &about, &d); err != nil {
				return e, err
			}
			e.What = said(action, about, d)
			switch {
			case e.Restricted:
				e.Matter = "A restricted matter"
			case d.Gone:
				e.Matter = "A deleted matter"
			}
			return e, nil
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Reading the log is an entry of its own, and no file is given without one. The
	// entries may come from a reader; the entry about reading them is written to the
	// main database, and if it cannot be, nothing is given.
	err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if first == "log.exported" {
			_, err := tx.Exec(ctx, `INSERT INTO core.activity (firm_id,person_id,matter_id,action,detail) VALUES ($1,$2,$3,$4,jsonb_build_object('entries',$5::int))`, who(ctx).FirmID(), who(ctx).PersonID(), ownMatter(filter), first, len(out))
			return err
		}
		return activity.Use(ctx, tx, ownMatter(filter), first, nil)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func ownMatter(f logFilter) *uuid.UUID {
	if f.owner {
		return f.matter
	}
	return nil
}

type logDetail struct {
	Gone                     bool
	Admin, Active, In        *bool
	Automatic                *bool // the firm's switch for work legalAI does by itself
	Allowed                  *bool // the firm's switch for a thread that reads two matters
	Outside                  *bool // the firm's switch for searches outside
	What, Format, Kind, Role string
	On, How                  string // a lawyer's decision on the AI's work
	Files                    []uuid.UUID
	Entries, Days            int
	Tokens                   int64
	Added, Removed           int
}

func (s *server) page(ctx context.Context, f logFilter) (Activity, error) {
	out, err := s.readLog(ctx, f, logPage+1, "activity.opened")
	more := len(out) > logPage
	if more {
		out = out[:logPage]
	}
	return Activity{Entries: out, More: more}, err
}

func (s *server) ReadActivity(ctx context.Context, r ReadActivityRequestObject) (ReadActivityResponseObject, error) {
	p := r.Params
	out, err := s.page(ctx, logFilter{matter: p.Matter, person: p.Person, kind: p.Kind, from: p.From, to: p.To, before: p.Before})
	return ReadActivity200JSONResponse(out), err
}

func (s *server) ReadMatterActivity(ctx context.Context, r ReadMatterActivityRequestObject) (ReadMatterActivityResponseObject, error) {
	p := r.Params
	out, err := s.page(ctx, logFilter{owner: true, matter: &r.MatterId, person: p.Person, kind: p.Kind, from: p.From, to: p.To, before: p.Before})
	return ReadMatterActivity200JSONResponse(out), err
}

func (s *server) ExportActivity(ctx context.Context, r ExportActivityRequestObject) (ExportActivityResponseObject, error) {
	p := r.Params
	body, size, name, err := s.logFile(ctx, logFilter{matter: p.Matter, person: p.Person, kind: p.Kind, from: p.From, to: p.To})
	if err != nil {
		return nil, err
	}
	return ExportActivity200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportActivity200ResponseHeaders{ContentDisposition: &name}}, nil
}

func (s *server) ExportMatterActivity(ctx context.Context, r ExportMatterActivityRequestObject) (ExportMatterActivityResponseObject, error) {
	p := r.Params
	body, size, name, err := s.logFile(ctx, logFilter{owner: true, matter: &r.MatterId, person: p.Person, kind: p.Kind, from: p.From, to: p.To})
	if err != nil {
		return nil, err
	}
	return ExportMatterActivity200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportMatterActivity200ResponseHeaders{ContentDisposition: &name}}, nil
}

func (s *server) logFile(ctx context.Context, f logFilter) (io.Reader, int64, string, error) {
	all, err := s.readLog(ctx, f, logMost+1, "log.exported")
	if err != nil {
		return nil, 0, "", err
	}
	now := time.Now().In(india)
	r := office.Report{Title: "Activity log", Notes: []string{"Saved from legalAI on " + now.Format("2 January 2006, 15:04") + ". Times are Indian time.", "It says who did what and when. It never holds questions, answers, file names or quotes."}}
	if len(all) > logMost {
		all = all[:logMost]
		r.Notes = append(r.Notes, fmt.Sprintf("Only the newest %d entries fit in one file. Choose a shorter period for the rest.", logMost))
	}
	g := office.Grid{Name: "Activity", Head: []string{"Day", "Time", "Person", "What", "Matter", "Client"}, Widths: []int{3, 2, 5, 8, 6, 5}}
	for _, e := range all {
		at := e.At.In(india)
		g.Rows = append(g.Rows, []office.Cell{{Day: time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)}, office.Text(at.Format("15:04:05")), office.Text(e.Who), office.Text(e.What), office.Text(e.Matter), office.Text(e.Client)})
	}
	r.Grids = []office.Grid{g}
	raw, err := office.Excel(r)
	return bytes.NewReader(raw), int64(len(raw)), fmt.Sprintf(`attachment; filename="activity-%s.xlsx"`, now.Format(time.DateOnly)), err
}

// said puts an entry into words. Whatever it does not know, it names plainly.
func said(action, about string, detail logDetail) string {
	isSet := func(b *bool) bool { return b != nil && *b }
	orElse := func(s, other string) string {
		if s == "" {
			return other
		}
		return s
	}
	someone, group := orElse(about, "someone"), orElse(about, "a group that was deleted")
	switch action {
	case "session.addin":
		return "Opened the Word add-in"
	case "session.started":
		return "Signed in"
	case "session.refused":
		return "Tried to sign in after being deactivated"
	case "session.wrong_login":
		return "A sign-in through another login was refused"
	case "sync.key_added":
		return "Made a key for user sync"
	case "sync.key_revoked":
		return "Ended a key for user sync"
	case "sync.person":
		if !isSet(detail.Active) {
			return "User sync deactivated " + someone
		}
		return "User sync saved " + someone
	case "sync.group":
		return "User sync saved a group: " + group
	case "sync.group_deleted":
		return "User sync deleted a group"
	case "sync.members":
		return fmt.Sprintf("User sync changed a group, %d added and %d removed: %s", detail.Added, detail.Removed, group)
	case "session.ended_everywhere":
		return "Signed out everywhere"
	case "session.ended":
		return "Signed out"
	case "client.created":
		return "Added a client"
	case "matter.created":
		return "Created the matter"
	case "matter.edited":
		return "Changed the matter's details"
	case "firm.two_matters":
		if isSet(detail.Allowed) {
			return "Let a thread read two matters"
		}
		return "Stopped threads from reading two matters"
	case "firm.microsoft":
		if isSet(detail.Allowed) {
			return "Connected the firm's Microsoft 365"
		}
		return "Disconnected the firm's Microsoft 365"
	case "account.microsoft":
		if isSet(detail.Allowed) {
			return "Connected their Microsoft account"
		}
		return "Disconnected their Microsoft account"
	case "firm.outside_searches":
		if isSet(detail.Outside) {
			return fmt.Sprintf("Let legalAI search outside the firm, sources allowed: %d", detail.Entries)
		}
		return "Stopped searches outside the firm"
	case "matter.kept_inside":
		return "Never search outside: turned on for this matter"
	case "matter.not_kept_inside":
		return "Never search outside: turned off for this matter"
	case "outside.search":
		if detail.How == "held" {
			return "A search outside the firm was held back"
		}
		return "Sent a search outside the firm"
	case "firm.automatic_work":
		if detail.Automatic != nil && *detail.Automatic {
			return "Let legalAI work by itself after files are added"
		}
		return "Stopped legalAI working by itself after files are added"
	case "firm.review_rule_added":
		return "Added a review rule for the firm"
	case "firm.review_rule_changed":
		return "Changed a review rule of the firm"
	case "firm.review_rule_removed":
		return "Removed a review rule of the firm"
	case "matter.opened":
		return "Opened the matter"
	case "member.changed":
		if detail.Role == "" {
			return "Changed who is on the matter: " + orElse(about, "a person")
		}
		return "Put " + someone + " on the matter as " + detail.Role
	case "group.role":
		if detail.Role == "" {
			return "Took a group off the matter: " + group
		}
		return "Put a group on the matter as " + detail.Role + ": " + group
	case "owner.given":
		return "Named " + someone + " as the new owner"
	case "person.added":
		return "Added a person: " + someone
	case "person.changed":
		if !isSet(detail.Active) {
			return "Deactivated " + someone
		}
		if isSet(detail.Admin) {
			return "Saved " + someone + " as an active admin"
		}
		return "Saved " + someone + " as active, not an admin"
	case "group.saved":
		return "Saved a group: " + group
	case "group.deleted":
		return "Deleted a group"
	case "group.member":
		if isSet(detail.In) {
			return "Put " + someone + " in a group"
		}
		return "Took " + someone + " out of a group"
	case "wall.added":
		return "Put up an ethical wall for " + someone
	case "wall.lifted":
		return "Lifted an ethical wall for " + someone
	case "decision.made":
		return decision(detail.On, detail.How)
	case "question.asked":
		return "Asked a question"
	case "matter.read_with":
		return "Asked a question in another matter that also read this one"
	case "source.opened":
		return "Opened a source in a file"
	case "model_call.opened":
		return "Opened the record of a model call"
	case "files.searched":
		return "Searched the files"
	case "work.started":
		return map[string]string{"task": "Started a longer task", "part": "Asked a part of a task again", "table": "Started filling a table", "dates": "Started looking for dates", "problems": "Started looking for problems", "draft": "Started writing a draft", "contract": "Started reviewing a contract", "brief": "Asked legalAI to go over the matter", "relations": "Started looking for related files"}[detail.Kind] + map[bool]string{true: "Started work", false: ""}[detail.Kind == ""]
	case "file.added":
		if detail.What == "sharepoint" {
			return "Added a file from SharePoint or OneDrive"
		}
		return "Uploaded a file"
	case "file.opened":
		return "Opened a file"
	case "file.saved":
		return "Saved a file to their computer"
	case "file.edited":
		return "Made a copy of a contract with tracked changes"
	case "file.retitled":
		return "Changed a file's title or kind"
	case "reading.right":
		return "Said a figure read from a scan is right"
	case "reading.corrected":
		return "Corrected a line read from a scan"
	case "reading.reopened":
		return "Opened a line read from a scan again for checking"
	case "file.unlocked":
		return "Unlocked a file with its password"
	case "file.read_anyway":
		return "Chose to read a copy of a file already in the matter"
	case "file.moved":
		if len(detail.Files) == 1 {
			return "Moved a file"
		}
		return fmt.Sprintf("Moved %d files", len(detail.Files))
	case "file.trashed":
		return "Put a file in the trash"
	case "file.restored":
		return "Brought a file back from the trash"
	case "file.erased":
		return "A file was erased after its time in the trash"
	case "deletion.asked":
		return "Asked for the matter to be deleted"
	case "deletion.withdrawn":
		return "Withdrew the request to delete the matter"
	case "deletion.approved":
		return "Approved deleting the matter, which is now in the trash"
	case "deletion.refused":
		return "Refused to delete the matter"
	case "deletion.restored":
		return "Brought the matter back from the trash"
	case "deletion.erased":
		return "The matter was erased, as approved"
	case "usage.limit":
		if detail.Tokens == 0 {
			return "Removed the monthly limit on model use"
		}
		return fmt.Sprintf("Set the monthly limit to %d tokens", detail.Tokens)
	case "person.invited":
		return "Sent " + someone + " an invitation to choose a password"
	case "person.password_code":
		if isSet(detail.In) {
			return "Turned on the code from an app for signing in with a password"
		}
		return "Turned off the code from an app for signing in with a password"
	case "person.approver":
		if isSet(detail.In) {
			return "Made " + someone + " a library approver"
		}
		return someone + " is no longer a library approver"
	case "library.suggested":
		return "Suggested " + libraryKind(detail.Kind) + " for the library"
	case "library.withdrawn":
		return "Withdrew a suggestion for the library"
	case "library.approved":
		return "Approved " + libraryKind(detail.Kind) + " for the library"
	case "library.refused":
		return "Refused " + libraryKind(detail.Kind) + " for the library"
	case "library.retired":
		return "Retired a library item"
	case "library.returned":
		return "Brought back a retired library item"
	case "library.owner":
		return "Made " + someone + " the owner of a library item"
	case "deletion.days":
		return fmt.Sprintf("Set the time in the trash to %d days", detail.Days)
	case "hold.placed":
		return "Placed a legal hold"
	case "hold.lift_asked":
		return "Asked to lift a legal hold"
	case "hold.lifted":
		return "Lifted a legal hold"
	case "folder.created":
		return "Created a folder"
	case "folder.renamed":
		return "Renamed a folder"
	case "folder.deleted":
		return "Deleted a folder"
	case "file.exported":
		if detail.Format == "addin" {
			return "Put edits of a contract review into Word"
		}
		return "Saved " + orElse(map[string]string{"table": "a table", "chronology": "the chronology", "findings": "the findings", "draft": "a draft", "contract": "a contract review", "written_document": "a document legalAI wrote"}[detail.What], "a file") + " as " + orElse(map[string]string{"excel": "Excel", "word": "Word"}[detail.Format], "a file")
	case "activity.opened":
		return "Opened the activity log"
	case "log.exported":
		return fmt.Sprintf("Saved the activity log as Excel, %d entries", detail.Entries)
	}
	return action
}

func libraryKind(kind string) string {
	if kind == "" {
		return "an item"
	}
	return "a " + kind
}

// decision says what a lawyer did with the AI's work, by kind and by what was
// decided. The log keeps no words of the item, so neither does the sentence.
func decision(on, how string) string {
	thing := map[string]string{"date": "a date the AI found", "time_limit": "a time limit the AI found", "date_check": "a date to check", "problem": "a problem the AI found",
		"cell": "a cell of a table", "edit": "an edit the AI proposed in a contract review", "rule": "a rule of a contract review", "fact": "a case fact", "relation": "how two files belong together"}[on]
	switch on + "/" + how {
	case "problem/one_right":
		return "Settled papers that disagree: one of them is right"
	case "problem/both_right":
		return "Settled papers that disagree: both are right"
	case "problem/paper_added":
		return "Added a paper to the requisition list"
	case "problem/paper_given":
		return "Gave a file for a paper on the requisition list"
	case "problem/paper_not_needed":
		return "Said a paper on the requisition list is not needed"
	case "problem/paper_needed":
		return "Put a paper back on the requisition list"
	case "time_limit/start_given":
		return "Gave the starting date of a time limit"
	case "cell/corrected":
		return "Corrected a cell of a table"
	case "edit/changed":
		return "Accepted an edit the AI proposed in a contract review, with other words"
	case "rule/settled":
		return "Marked a rule of a contract review as dealt with"
	case "rule/unsettled":
		return "Opened a rule of a contract review again"
	case "draft/ready":
		return "Marked a draft as ready"
	case "draft/not_ready":
		return "Marked a draft as not ready after all"
	case "draft/outline":
		return "Changed the outline of a draft"
	case "written_document/ready":
		return "Marked a document legalAI wrote as ready"
	case "written_document/not_ready":
		return "Marked a document legalAI wrote as not ready after all"
	case "written_document/added":
		return "Added a document legalAI wrote to the matter"
	case "section/version":
		return "Went back to another version of a section of a draft"
	case "paragraph/confirmed":
		return "Confirmed a paragraph of a draft that was marked check this"
	case "paragraph/edited":
		return "Changed a paragraph of a draft"
	case "paragraph/removed":
		return "Took a passage out of a draft"
	case "paragraph/reopened":
		return "Opened a paragraph of a draft again for checking"
	case "paragraph/added":
		return "Wrote a paragraph of a draft"
	case "relation/added":
		return "Said how two files belong together"
	case "relation/dismissed":
		return "Said that two files are not related"
	case "relation/reopened":
		return "Took back a decision on how two files belong together"
	case "fact/saved":
		return "Saved a case fact"
	case "fact/edited":
		return "Changed a case fact"
	case "fact/deleted":
		return "Deleted a case fact"
	}
	verb := map[string]string{"confirmed": "Confirmed", "dismissed": "Dismissed", "accepted": "Accepted", "rejected": "Rejected", "reopened": "Opened again"}[how]
	if thing == "" || verb == "" {
		return "Decided about the AI's work"
	}
	return verb + " " + thing
}
