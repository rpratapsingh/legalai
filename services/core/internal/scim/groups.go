package scim

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type group struct {
	id             uuid.UUID
	external, name string
	members        []uuid.UUID
}

func (g group) json() any {
	members := make([]any, len(g.members))
	for i, m := range g.members {
		members[i] = map[string]any{"value": m, "type": "User"}
	}
	return map[string]any{"schemas": []string{groupSchema}, "id": g.id, "externalId": g.external, "displayName": g.name, "members": members, "meta": map[string]any{"resourceType": "Group"}}
}

func (h *Handler) groups(r *http.Request, tx pgx.Tx, key []byte, one *uuid.UUID, name, external string, skip, limit int) (all []group, total int64, err error) {
	rows, err := tx.Query(r.Context(), `SELECT id, external_id, name, members, total FROM core.sync_groups($1,$2,$3,$4,$5,$6)`, key, one, orNil(name), orNil(external), skip, limit)
	if err != nil {
		return nil, 0, err
	}
	all, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (g group, err error) {
		return g, row.Scan(&g.id, &g.external, &g.name, &g.members, &total)
	})
	return all, total, err
}

func (h *Handler) oneGroup(r *http.Request, tx pgx.Tx, key []byte, which uuid.UUID) (group, error) {
	all, _, err := h.groups(r, tx, key, &which, "", "", 0, 1)
	if err != nil || len(all) == 0 {
		return group{}, errors.Join(err, pgx.ErrNoRows)
	}
	return all[0], nil
}

func (h *Handler) listGroups(w http.ResponseWriter, r *http.Request) {
	field, value, skip, limit, err := asked(r, "displayName", "externalId")
	if err != nil {
		fail(w, r, err)
		return
	}
	name, external := value, ""
	if field == "externalId" {
		name, external = "", value
	}
	without := strings.Contains(strings.ToLower(r.URL.Query().Get("excludedAttributes")), "members")
	var out []any
	var total int64
	if field == "" || value != "" {
		err = h.do(r, func(tx pgx.Tx, key []byte) error {
			all, n, err := h.groups(r, tx, key, nil, name, external, skip, limit)
			for _, g := range all {
				j := g.json().(map[string]any)
				if without {
					delete(j, "members")
				}
				out = append(out, j)
			}
			total = n
			return err
		})
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, page(out, total, skip+1))
}

func (h *Handler) getGroup(w http.ResponseWriter, r *http.Request) {
	which, err := id(r)
	var g group
	if err == nil {
		err = h.do(r, func(tx pgx.Tx, key []byte) (err error) { g, err = h.oneGroup(r, tx, key, which); return err })
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, g.json())
}

type member struct{ Value string }

func ids(all []member) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, len(all))
	for i, m := range all {
		v, err := uuid.Parse(m.Value)
		if err != nil {
			return nil, badRequest{"invalidValue", "a member is not a user's id"}
		}
		out[i] = v
	}
	return out, nil
}

func (g *group) check() error {
	if g.name, g.external = strings.TrimSpace(g.name), strings.TrimSpace(g.external); g.name == "" || len([]rune(g.name)) > 100 || len(g.external) > 200 || strings.ContainsRune(g.name+g.external, 0) {
		return badRequest{"invalidValue", "displayName needs 1 to 100 letters"}
	}
	return nil
}

func (h *Handler) saveGroup(w http.ResponseWriter, r *http.Request) {
	var which *uuid.UUID
	code := http.StatusCreated
	if r.Method == http.MethodPut {
		v, err := id(r)
		if err != nil {
			fail(w, r, err)
			return
		}
		which, code = &v, http.StatusOK
	}
	var b struct {
		DisplayName, ExternalID string
		Members                 []member
	}
	err := read(r, &b)
	g := group{name: b.DisplayName, external: b.ExternalID}
	var people []uuid.UUID
	if err == nil {
		people, err = ids(b.Members)
	}
	if err == nil {
		err = g.check()
	}
	if err == nil {
		err = h.do(r, func(tx pgx.Tx, key []byte) (err error) {
			if err := tx.QueryRow(r.Context(), `SELECT core.sync_save_group($1,$2,$3,$4)`, key, which, g.external, g.name).Scan(&g.id); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `SELECT core.sync_members($1,$2,$3,'replace')`, key, g.id, people); err != nil {
				return err
			}
			g, err = h.oneGroup(r, tx, key, g.id)
			return err
		})
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	answer(w, code, g.json())
}

var oneMember = regexp.MustCompile(`(?i)^members\[value eq "([^"]+)"\]$`)

func (h *Handler) patchGroup(w http.ResponseWriter, r *http.Request) {
	which, err := id(r)
	var p patch
	if err == nil {
		err = read(r, &p)
	}
	if err == nil {
		err = h.do(r, func(tx pgx.Tx, key []byte) error {
			target, err := h.oneGroup(r, tx, key, which)
			if err != nil {
				return err
			}
			before := target
			move := func(how string, raw json.RawMessage) error {
				var all []member
				if len(raw) > 0 && json.Unmarshal(raw, &all) != nil {
					var one member // a single one without a list
					if json.Unmarshal(raw, &one) != nil {
						return badRequest{"invalidValue", "members must be a list"}
					}
					all = []member{one}
				}
				people, err := ids(all)
				if err != nil {
					return err
				}
				_, err = tx.Exec(r.Context(), `SELECT core.sync_members($1,$2,$3,$4)`, key, which, people, how)
				return err
			}
			for _, o := range p.Operations {
				op, path := strings.ToLower(o.Op), strings.ToLower(o.Path)
				if op != "add" && op != "replace" && op != "remove" {
					return badRequest{"invalidSyntax", "unknown operation"}
				}
				fields := map[string]json.RawMessage{path: o.Value}
				if path == "" {
					given := map[string]json.RawMessage{}
					if json.Unmarshal(o.Value, &given) != nil {
						return badRequest{"invalidValue", "an object was expected"}
					}
					fields = map[string]json.RawMessage{}
					for k, v := range given {
						fields[strings.ToLower(k)] = v
					}
				}
				for field, v := range fields {
					switch m := oneMember.FindStringSubmatch(field); {
					case m != nil && op == "remove":
						v, _ = json.Marshal([]member{{m[1]}})
						err = move("remove", v)
					case field == "members" && op == "remove" && len(v) == 0:
						err = move("replace", nil) // all of them
					case field == "members":
						err = move(op, v)
					case field == "displayname" && op != "remove":
						target.name, err = text(v)
					case field == "externalid" && op != "remove":
						target.external, err = text(v)
					}
					if err != nil {
						return err
					}
				}
			}
			if target.name == before.name && target.external == before.external {
				return nil
			}
			if err := target.check(); err != nil {
				return err
			}
			_, err = tx.Exec(r.Context(), `SELECT core.sync_save_group($1,$2,$3,$4)`, key, which, target.external, target.name)
			return err
		})
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent) // the answer could be thousands of members long
}

func (h *Handler) removeGroup(w http.ResponseWriter, r *http.Request) {
	which, err := id(r)
	if err == nil {
		err = h.do(r, func(tx pgx.Tx, key []byte) error {
			_, err := tx.Exec(r.Context(), `SELECT core.sync_delete_group($1,$2)`, key, which)
			return err
		})
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
