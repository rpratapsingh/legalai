// Package microsoft connects a firm to its Microsoft 365 and brings files from
// SharePoint and OneDrive into a matter. legalAI only reads there.
//
// An admin connects the firm, which records whose Microsoft 365 it is. Each person
// then connects their own account, and Microsoft itself decides what it opens. There
// is no key for the whole firm.
package microsoft

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	out "legalai.local/legalai/contracts/gen/go/outboundv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/people"
)

// How a sign-in or an import ended, when it did not work and a person can do something.
const (
	Waiting      = "waiting"
	Connected    = "connected"
	Expired      = "expired"
	SignedOut    = "signed_out"
	NeedsAccount = "needs_account"
	NoAccess     = "no_access"
	OtherAccount = "other_account" // not the address this person has in legalAI
	OtherFirm    = "other_firm"    // not the Microsoft 365 the firm signs in with
)

type Service struct {
	DB       *firmdb.DB
	Outbound out.MicrosoftServiceClient // nil when this installation has no way out
	Seal     *Sealer                    // nil when no key is set
	Files    Store
}

func (s *Service) Ready() bool { return s != nil && s.Outbound != nil && s.Seal != nil }

type State struct {
	Ready, Firm, Mine bool
	Address           string
	At                *time.Time
	By                string
}

func (s *Service) State(ctx context.Context) (State, error) {
	st := State{Ready: s.Ready()}
	return st, s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT f.at, coalesce(nullif(p.name, ''), p.email) FROM core.microsoft_firms f JOIN core.people p ON p.firm_id = f.firm_id AND p.id = f.connected_by WHERE f.firm_id = core.my_firm()`).Scan(&st.At, &st.By)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		st.Firm = true
		err = tx.QueryRow(ctx, `SELECT address FROM core.microsoft_accounts WHERE firm_id = core.my_firm() AND person_id = core.me()`).Scan(&st.Address)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		st.Mine = err == nil
		return err
	})
}

type SignIn struct {
	Code, Address string
	Ends          time.Time
	Pause         int
}

// Start asks Microsoft for a one-time code, for the firm when an admin connects it, and
// otherwise for the person's own account, which must be the firm's.
func (s *Service) Start(ctx context.Context, ofFirm bool) (SignIn, error) {
	if !s.Ready() {
		return SignIn{}, rpcerr.ErrNotFound
	}
	me := authz.From(ctx)
	var tenant string
	if err := s.DB.Write(ctx, me, func(tx pgx.Tx) error {
		if ofFirm {
			if err := people.Admin(ctx, tx); err != nil {
				return err
			}
		}
		err := tx.QueryRow(ctx, `SELECT tenant FROM core.microsoft_firms WHERE firm_id = core.my_firm()`).Scan(&tenant)
		if ofFirm && err == nil {
			return rpcerr.ErrTaken
		}
		if ofFirm && errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}); err != nil {
		return SignIn{}, err
	}
	r, err := s.Outbound.StartSignIn(authz.Pass(ctx, me), &out.StartSignInRequest{Tenant: tenant})
	if err != nil {
		return SignIn{}, err
	}
	sealed, err := s.Seal.seal("code", me.FirmID(), me.PersonID(), r.DeviceCode)
	if err != nil {
		return SignIn{}, err
	}
	in := SignIn{Code: r.UserCode, Address: r.Address, Ends: time.Now().Add(time.Duration(r.Seconds) * time.Second), Pause: int(max(r.Pause, 1))}
	return in, s.DB.Write(ctx, me, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO core.microsoft_sign_ins (firm_id, person_id, of_firm, tenant, sealed, ends_at, pause, ask_after)
			VALUES (core.my_firm(), core.me(), $1, $2, $3, $4, $5::integer, now() + make_interval(secs => $5::integer))
			ON CONFLICT (firm_id, person_id) DO UPDATE SET of_firm = EXCLUDED.of_firm, tenant = EXCLUDED.tenant, sealed = EXCLUDED.sealed, ends_at = EXCLUDED.ends_at, pause = EXCLUDED.pause, ask_after = EXCLUDED.ask_after`,
			ofFirm, tenant, sealed, in.Ends, in.Pause)
		return err
	})
}

// keys are what is sealed for a person.
type keys struct {
	Access, Refresh string
	Until           time.Time
}

// Finish asks Microsoft once whether the person is done, no more often than it allows.
// The account must have the person's own address, so a code that someone else was
// talked into typing connects nothing.
func (s *Service) Finish(ctx context.Context) (string, error) {
	if !s.Ready() {
		return "", rpcerr.ErrNotFound
	}
	person := authz.From(ctx)
	var ofFirm, early, late bool
	var tenant, device string
	var sealed []byte
	err := s.DB.Write(ctx, person, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT of_firm, tenant, sealed, ask_after > now(), ends_at < now() FROM core.microsoft_sign_ins WHERE firm_id = core.my_firm() AND person_id = core.me() FOR UPDATE`).
			Scan(&ofFirm, &tenant, &sealed, &early, &late); err != nil || early || late {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE core.microsoft_sign_ins SET ask_after = now() + make_interval(secs => pause) WHERE firm_id = core.my_firm() AND person_id = core.me()`)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && late:
		return Expired, nil
	case err != nil:
		return "", err
	case early:
		return Waiting, nil
	}
	if err := s.Seal.open("code", person.FirmID(), person.PersonID(), sealed, &device); err != nil {
		return Expired, nil
	}
	r, err := s.Outbound.FinishSignIn(authz.Pass(ctx, person), &out.FinishSignInRequest{Tenant: tenant, DeviceCode: device})
	if err != nil {
		return "", err
	}
	if r.Problem == Waiting {
		return Waiting, nil
	}
	ended := r.Problem
	if ended == SignedOut {
		ended = Expired
	}
	var locked []byte
	if ended == "" {
		if r.Keys == nil {
			return "", errors.New("microsoft: no keys")
		}
		if locked, err = s.lock(person, r.Keys); err != nil {
			return "", err
		}
	}
	return ended, s.DB.Write(ctx, person, func(tx pgx.Tx) error {
		// The very sign-in that was asked about, and only once: a newer one stays.
		done, err := tx.Exec(ctx, `DELETE FROM core.microsoft_sign_ins WHERE firm_id = core.my_firm() AND person_id = core.me() AND sealed = $1`, sealed)
		if err != nil || ended != "" {
			return err
		}
		if done.RowsAffected() != 1 {
			ended = Expired
			return nil
		}
		ended, err = keep(ctx, tx, ofFirm, r.Keys, locked)
		return err
	})
}

func keep(ctx context.Context, tx pgx.Tx, ofFirm bool, k *out.MicrosoftKeys, locked []byte) (string, error) {
	var email string
	if err := tx.QueryRow(ctx, `SELECT lower(email) FROM core.people WHERE firm_id = core.my_firm() AND id = core.me() AND active`).Scan(&email); err != nil {
		return "", err
	}
	if !slices.Contains(k.Addresses, email) {
		return OtherAccount, nil
	}
	tenant := strings.ToLower(k.Tenant)
	var fits bool
	if ofFirm {
		if err := people.Admin(ctx, tx); err != nil {
			return "", err
		}
		// A firm that signs in with Microsoft connects that same Microsoft 365.
		if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM core.firm_ways WHERE firm_id = core.my_firm() AND way = 'microsoft')
			OR EXISTS (SELECT 1 FROM core.firm_ways WHERE firm_id = core.my_firm() AND way = 'microsoft' AND proof = $1)`, tenant).Scan(&fits); err != nil {
			return "", err
		}
		if !fits {
			return OtherFirm, nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO core.microsoft_firms (firm_id, tenant, connected_by) VALUES (core.my_firm(), $1, core.me())`, tenant); err != nil {
			return "", err // 23505: another admin was quicker
		}
		if err := activity.Note(ctx, tx, nil, "firm.microsoft", map[string]any{"allowed": true}); err != nil {
			return "", err
		}
	} else if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.microsoft_firms WHERE firm_id = core.my_firm() AND tenant = $1)`, tenant).Scan(&fits); err != nil {
		return "", err
	} else if !fits {
		return OtherFirm, nil // or the firm was disconnected meanwhile
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.microsoft_accounts (firm_id, person_id, address, sealed) VALUES (core.my_firm(), core.me(), $1, $2)
		ON CONFLICT (firm_id, person_id) DO UPDATE SET address = EXCLUDED.address, sealed = EXCLUDED.sealed, at = now()`, email, locked); err != nil {
		return "", err
	}
	return Connected, activity.Note(ctx, tx, nil, "account.microsoft", map[string]any{"allowed": true})
}

func (s *Service) lock(me authz.AccessScope, k *out.MicrosoftKeys) ([]byte, error) {
	return s.Seal.seal("keys", me.FirmID(), me.PersonID(), keys{k.Access, k.Refresh, time.Now().Add(time.Duration(k.Seconds) * time.Second)})
}

// End forgets the firm's connection and with it every person's keys, or one person's own.
func (s *Service) End(ctx context.Context, ofFirm bool) error {
	return s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		statement, action := `DELETE FROM core.microsoft_accounts WHERE firm_id = core.my_firm() AND person_id = core.me()`, "account.microsoft"
		if ofFirm {
			if err := people.Admin(ctx, tx); err != nil {
				return err
			}
			statement, action = `DELETE FROM core.microsoft_firms WHERE firm_id = core.my_firm()`, "firm.microsoft"
		}
		// A code that still waits to be typed must not connect it again.
		if _, err := tx.Exec(ctx, `DELETE FROM core.microsoft_sign_ins WHERE firm_id = core.my_firm() AND ($1 OR person_id = core.me())`, ofFirm); err != nil {
			return err
		}
		done, err := tx.Exec(ctx, statement)
		if err != nil || done.RowsAffected() == 0 {
			return err
		}
		return activity.Note(ctx, tx, nil, action, map[string]any{"allowed": false})
	})
}

// access gives a key that works for some minutes more, renewing it when needed. It
// answers SignedOut when Microsoft wants the person to sign in again, and NeedsAccount
// when they never did.
func (s *Service) access(ctx context.Context, me authz.AccessScope) (key, problem string, err error) {
	var sealed []byte
	var tenant string
	err = s.DB.Write(ctx, me, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT a.sealed, f.tenant FROM core.microsoft_accounts a JOIN core.microsoft_firms f ON f.firm_id = a.firm_id JOIN core.people p ON p.firm_id = a.firm_id AND p.id = a.person_id AND p.active AND lower(p.email) = a.address WHERE a.firm_id = core.my_firm() AND a.person_id = core.me()`).Scan(&sealed, &tenant)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", NeedsAccount, nil
	}
	if err != nil {
		return "", "", err
	}
	var have keys
	if err := s.Seal.open("keys", me.FirmID(), me.PersonID(), sealed, &have); err != nil {
		return "", SignedOut, s.forget(ctx, me, sealed) // sealed with a key that was since changed
	}
	if time.Until(have.Until) > 5*time.Minute {
		return have.Access, "", nil
	}
	r, err := s.Outbound.RenewKeys(authz.Pass(ctx, me), &out.RenewKeysRequest{Tenant: tenant, Refresh: have.Refresh})
	if err != nil {
		return "", "", err
	}
	if r.Problem != "" || r.Keys == nil {
		return "", SignedOut, s.forget(ctx, me, sealed)
	}
	locked, err := s.lock(me, r.Keys)
	if err != nil {
		return "", "", err
	}
	// Only the keys that were renewed are replaced, never those of an account connected
	// meanwhile. Someone who disconnected meanwhile is signed out.
	key = r.Keys.Access
	return key, problem, s.DB.Write(ctx, me, func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `UPDATE core.microsoft_accounts SET sealed = $1 WHERE firm_id = core.my_firm() AND person_id = core.me() AND sealed = $2`, locked, sealed)
		if err != nil || done.RowsAffected() == 1 {
			return err
		}
		var still bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.microsoft_accounts WHERE firm_id = core.my_firm() AND person_id = core.me())`).Scan(&still); err != nil {
			return err
		}
		if !still {
			key, problem = "", SignedOut
		}
		return nil
	})
}

// forget drops keys that Microsoft no longer takes, so that the person is asked to
// connect again.
func (s *Service) forget(ctx context.Context, me authz.AccessScope, sealed []byte) error {
	return s.DB.Write(ctx, me, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM core.microsoft_accounts WHERE firm_id = core.my_firm() AND person_id = core.me() AND sealed = $1`, sealed)
		return err
	})
}
