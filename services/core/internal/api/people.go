package api

import (
	"context"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The database functions decide who may do each of these. Someone who may not is
// told "not found", like for a matter they cannot see.

func (s *server) change(ctx context.Context, query string, args ...any) error {
	return s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
}

func (s *server) ListPeople(ctx context.Context, _ ListPeopleRequestObject) (ListPeopleResponseObject, error) {
	var out []PersonInfo
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT u.id, u.name, u.email, u.is_admin, u.is_library_approver, u.active, u.synced FROM core.people u WHERE NOT u.is_reviewer
			AND (u.active OR EXISTS (SELECT 1 FROM core.people m WHERE m.id=core.me() AND m.is_admin)) ORDER BY u.active DESC, lower(coalesce(nullif(u.name,''), u.email)), u.id`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p PersonInfo, err error) {
			return p, row.Scan(&p.Id, &p.Name, &p.Email, &p.IsAdmin, &p.IsLibraryApprover, &p.Active, &p.Synced)
		})
		return err
	})
	return ListPeople200JSONResponse{People: out}, err
}

func (s *server) AddPerson(ctx context.Context, r AddPersonRequestObject) (AddPersonResponseObject, error) {
	if err := s.change(ctx, `SELECT core.must_be_admin()`); err != nil { // before saying what is wrong with the form
		return nil, err
	}
	name, err := clean(&r.Body.Name, 100, false)
	address := strings.ToLower(strings.TrimSpace(r.Body.Email))
	parsed, bad := mail.ParseAddress(address)
	if err != nil || bad != nil || parsed.Address != address || len(address) > 254 || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	return AddPerson204Response{}, s.change(ctx, `SELECT core.add_person($1,$2,$3,$4)`, r.Body.Id, address, name, r.Body.IsAdmin)
}

func (s *server) ChangePerson(ctx context.Context, r ChangePersonRequestObject) (ChangePersonResponseObject, error) {
	name, err := clean(&r.Body.Name, 100, false)
	if err != nil {
		return nil, err
	}
	return ChangePerson204Response{}, s.change(ctx, `SELECT core.change_person($1,$2,$3,$4)`, r.PersonId, name, r.Body.IsAdmin, r.Body.Active)
}

func (s *server) ListGroups(ctx context.Context, _ ListGroupsRequestObject) (ListGroupsResponseObject, error) {
	var out []Group
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT g.id, g.name, ARRAY(SELECT m.person_id FROM core.group_members m WHERE m.group_id=g.id ORDER BY m.person_id), g.synced FROM core.groups g ORDER BY lower(g.name)`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (g Group, err error) {
			return g, row.Scan(&g.Id, &g.Name, &g.Members, &g.Synced)
		})
		return err
	})
	return ListGroups200JSONResponse{Groups: out}, err
}

func (s *server) SaveGroup(ctx context.Context, r SaveGroupRequestObject) (SaveGroupResponseObject, error) {
	name, err := clean(&r.Body.Name, 100, true)
	if err != nil {
		return nil, err
	}
	return SaveGroup204Response{}, s.change(ctx, `SELECT core.save_group($1,$2)`, r.GroupId, name)
}

func (s *server) DeleteGroup(ctx context.Context, r DeleteGroupRequestObject) (DeleteGroupResponseObject, error) {
	return DeleteGroup204Response{}, s.change(ctx, `SELECT core.delete_group($1)`, r.GroupId)
}

func (s *server) AddToGroup(ctx context.Context, r AddToGroupRequestObject) (AddToGroupResponseObject, error) {
	return AddToGroup204Response{}, s.change(ctx, `SELECT core.set_group_member($1,$2,true)`, r.GroupId, r.PersonId)
}

func (s *server) RemoveFromGroup(ctx context.Context, r RemoveFromGroupRequestObject) (RemoveFromGroupResponseObject, error) {
	return RemoveFromGroup204Response{}, s.change(ctx, `SELECT core.set_group_member($1,$2,false)`, r.GroupId, r.PersonId)
}

func (s *server) GetAccess(ctx context.Context, r GetAccessRequestObject) (GetAccessResponseObject, error) {
	out := Access{}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matters WHERE id=$1`, r.MatterId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT u.id, u.name, u.email, m.role, u.id IN (SELECT core.kept_out($1)) FROM core.matter_members m JOIN core.people u ON u.firm_id=m.firm_id AND u.id=m.person_id
			WHERE m.matter_id=$1 AND u.active ORDER BY array_position(ARRAY['owner','editor','viewer'], m.role), lower(coalesce(nullif(u.name,''), u.email))`, r.MatterId)
		if err != nil {
			return err
		}
		if out.People, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p AccessPerson, err error) {
			return p, row.Scan(&p.Id, &p.Name, &p.Email, &p.Role, &p.KeptOut)
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT g.id, g.name, p.role, (SELECT count(*) FROM core.group_members m WHERE m.group_id=g.id), (SELECT count(*) FROM core.group_members m WHERE m.group_id=g.id AND m.person_id IN (SELECT core.kept_out($1))) FROM core.matter_groups p JOIN core.groups g ON g.firm_id=p.firm_id AND g.id=p.group_id
			WHERE p.matter_id=$1 ORDER BY lower(g.name)`, r.MatterId); err != nil {
			return err
		}
		out.Groups, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (g AccessGroup, err error) {
			return g, row.Scan(&g.Id, &g.Name, &g.Role, &g.Members, &g.KeptOut)
		})
		return err
	})
	return GetAccess200JSONResponse(out), err
}

func (s *server) SetGroupRole(ctx context.Context, r SetGroupRoleRequestObject) (SetGroupRoleResponseObject, error) {
	return SetGroupRole204Response{}, s.change(ctx, `SELECT core.set_group_role($1,$2,$3)`, r.MatterId, r.GroupId, string(r.Body.Role))
}

func (s *server) RemoveGroupRole(ctx context.Context, r RemoveGroupRoleRequestObject) (RemoveGroupRoleResponseObject, error) {
	return RemoveGroupRole204Response{}, s.change(ctx, `SELECT core.set_group_role($1,$2,NULL)`, r.MatterId, r.GroupId)
}

func (s *server) ListOrphans(ctx context.Context, _ ListOrphansRequestObject) (ListOrphansResponseObject, error) {
	var out []Orphan
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT matter, name, client FROM core.matters_without_owner()`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (o Orphan, err error) { return o, row.Scan(&o.Id, &o.Name, &o.ClientName) })
		return err
	})
	return ListOrphans200JSONResponse{Matters: out}, err
}

func (s *server) GiveOwner(ctx context.Context, r GiveOwnerRequestObject) (GiveOwnerResponseObject, error) {
	return GiveOwner204Response{}, s.change(ctx, `SELECT core.give_owner($1,$2)`, r.MatterId, r.Body.PersonId)
}
