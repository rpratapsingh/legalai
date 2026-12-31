package microsoft

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	out "legalai.local/legalai/contracts/gen/go/outboundv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/graph"
	"legalai.local/legalai/libs/go/rpcerr"
)

// Store gives a place in quarantine to put one file.
type Store interface {
	DropURL(ctx context.Context, key string) (string, error)
}

// Found is one file behind a link. Key says which, for Add.
type Found struct {
	Key, Name, Path string
	Bytes           int64
	Malware         bool
	origin          origin
	page            string
}

// origin says how to fetch a file. It is sealed: a link that anyone may open is a key.
type origin struct{ Drive, ID, Link string }

// Look lists what is behind a link, as this person's own account sees it. One without
// an account sees only a file that anyone with the link may open.
func (s *Service) Look(ctx context.Context, link string) (all []Found, problem string, err error) {
	if !s.Ready() {
		return nil, "", rpcerr.ErrNotFound
	}
	me := authz.From(ctx)
	access, missing, err := s.access(ctx, me)
	if err != nil {
		return nil, "", err
	}
	var r *out.LookAtLinkResponse
	if access != "" {
		if r, err = s.Outbound.LookAtLink(authz.Pass(ctx, me), &out.LookAtLinkRequest{Access: access, Link: link}); err != nil {
			return nil, "", err
		}
		if r.Problem == NoAccess || r.Problem == SignedOut {
			missing, access = r.Problem, "" // another firm's link may still be open to anyone
		}
	}
	if access == "" {
		if r, err = s.Outbound.LookAtLink(authz.Pass(ctx, me), &out.LookAtLinkRequest{Link: link}); err != nil {
			return nil, "", err
		}
		if r.Problem == NeedsAccount {
			r.Problem = missing
		}
	}
	for _, f := range r.Files {
		x := Found{Key: f.Drive + "/" + f.Id, Name: f.Name, Path: f.Path, Bytes: f.Bytes, Malware: f.Malware, page: f.Page, origin: origin{Drive: f.Drive, ID: f.Id}}
		if access == "" {
			x.Key, x.page, x.origin = "link", "", origin{Link: link}
		}
		all = append(all, x)
	}
	return all, r.Problem, nil
}

// Remember writes where a new file is to be fetched from, in the transaction that adds it.
func (s *Service) Remember(ctx context.Context, tx pgx.Tx, me authz.AccessScope, file uuid.UUID, link string, f Found) error {
	sealed, err := s.Seal.seal("origin", me.FirmID(), file, f.origin)
	if err != nil {
		return err
	}
	place := graph.Host(f.page)
	if place == "" {
		place = graph.Host(link)
	}
	_, err = tx.Exec(ctx, `INSERT INTO core.file_origins (firm_id, file_id, place, page, sealed) VALUES (core.my_firm(), $1, $2, $3, $4)`, file, place, f.page, sealed)
	return err
}

// Collect brings one file into quarantine, as the person who added it. Microsoft is asked
// again, so someone who lost access since then gets nothing. A file that was uploaded, or
// fetched before, is left alone.
func (s *Service) Collect(ctx context.Context, person authz.AccessScope, matter, file uuid.UUID, most int64) (problem string, err error) {
	var sealed []byte
	var expected int64
	err = s.DB.Write(ctx, person, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT o.sealed, f.bytes FROM core.file_origins o JOIN core.files f ON f.firm_id = o.firm_id AND f.id = o.file_id WHERE o.firm_id = core.my_firm() AND o.file_id = $1`, file).Scan(&sealed, &expected)
	})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && sealed == nil {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !s.Ready() {
		return SignedOut, nil
	}
	var from origin
	if err := s.Seal.open("origin", person.FirmID(), file, sealed, &from); err != nil {
		return SignedOut, nil
	}
	ask := &out.FetchFileRequest{Drive: from.Drive, Id: from.ID, Link: from.Link, MostBytes: most, ExpectedBytes: expected}
	if from.Link == "" {
		if ask.Access, problem, err = s.access(ctx, person); err != nil || problem != "" {
			if problem == NeedsAccount {
				problem = SignedOut
			}
			return problem, err
		}
	}
	if ask.UploadUrl, err = s.Files.DropURL(ctx, files.Key(person.FirmID(), matter, file, "original")); err != nil {
		return "", errors.New("microsoft: no place in quarantine")
	}
	r, err := s.Outbound.FetchFile(authz.Pass(ctx, person), ask)
	if err != nil {
		return "", err
	}
	if r.Problem == NeedsAccount { // the link was closed since
		r.Problem = NoAccess
	}
	if r.Problem != "" {
		return r.Problem, nil
	}
	return "", s.DB.Write(ctx, person, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE core.files SET bytes = $2 WHERE firm_id = core.my_firm() AND id = $1`, file, r.Bytes); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE core.file_origins SET sealed = NULL WHERE firm_id = core.my_firm() AND file_id = $1`, file)
		return err
	})
}
