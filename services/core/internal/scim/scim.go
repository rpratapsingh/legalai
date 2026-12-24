// Package scim lets a firm's own directory, such as Entra ID or Okta, add and
// remove its people and groups by itself (RFC 7643 and 7644). The key names the
// firm. Nothing a directory sends can reach another firm or make an admin.
package scim

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"
	"log/slog"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/services/core/internal/pace"
)

const (
	userSchema  = "urn:ietf:params:scim:schemas:core:2.0:User"
	groupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"
	listSchema  = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	errorSchema = "urn:ietf:params:scim:api:messages:2.0:Error"
	pageMost    = 200
	bodyMost    = 1 << 20
)

type Handler struct {
	db   *firmdb.DB
	pace *pace.Limit
}

type keyHash struct{}

func New(db *firmdb.DB, perMinute int) http.Handler {
	h := &Handler{db, pace.New(perMinute)}
	r := chi.NewRouter()
	r.Use(h.key)
	r.Get("/ServiceProviderConfig", func(w http.ResponseWriter, _ *http.Request) {
		no := map[string]any{"supported": false}
		answer(w, http.StatusOK, map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"}, "patch": map[string]any{"supported": true},
			"bulk": map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0}, "filter": map[string]any{"supported": true, "maxResults": pageMost}, "changePassword": no, "sort": no, "etag": no,
			"authenticationSchemes": []any{map[string]any{"type": "oauthbearertoken", "name": "Bearer key", "description": "A key made in the control center"}}})
	})
	r.Get("/ResourceTypes", func(w http.ResponseWriter, _ *http.Request) {
		kind := func(name, at, schema string) any {
			return map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": name, "name": name, "endpoint": at, "schema": schema}
		}
		answer(w, http.StatusOK, page([]any{kind("User", "/Users", userSchema), kind("Group", "/Groups", groupSchema)}, 2, 1))
	})
	r.Get("/Users", h.listUsers)
	r.Post("/Users", h.saveUser)
	r.Get("/Users/{id}", h.getUser)
	r.Put("/Users/{id}", h.saveUser)
	r.Patch("/Users/{id}", h.patchUser)
	r.Delete("/Users/{id}", h.removeUser)
	r.Get("/Groups", h.listGroups)
	r.Post("/Groups", h.saveGroup)
	r.Get("/Groups/{id}", h.getGroup)
	r.Put("/Groups/{id}", h.saveGroup)
	r.Patch("/Groups/{id}", h.patchGroup)
	r.Delete("/Groups/{id}", h.removeGroup)
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { refuse(w, http.StatusNotFound, "", "not found") })
	return r
}

// key checks the key before anything else is read, also on pages that hold nothing.
func (h *Handler) key(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, given, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "bearer") || given == "" || len(given) > 200 {
			refuse(w, http.StatusUnauthorized, "", "send the key as a bearer token")
			return
		}
		hash := sha256.Sum256([]byte(strings.TrimSpace(given)))
		var firm uuid.UUID
		if err := h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `SELECT core.sync_firm($1)`, hash[:]).Scan(&firm)
		}); err != nil {
			fail(w, r, err)
			return
		}
		if !h.pace.Allow(firm, time.Now()) {
			w.Header().Set("Retry-After", "60")
			refuse(w, http.StatusTooManyRequests, "", "too many requests, try again in a minute")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, bodyMost)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyHash{}, hash[:])))
	})
}

// do runs one request's steps: core.sync_firm checks the key again and acts for
// its firm, and the steps run as core_sync, which may do only what user sync does.
func (h *Handler) do(r *http.Request, fn func(tx pgx.Tx, key []byte) error) error {
	key := r.Context().Value(keyHash{}).([]byte)
	return h.db.BeforeSignIn(r.Context(), func(tx pgx.Tx) error {
		var firm uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT core.sync_firm($1)`, key).Scan(&firm); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `SET LOCAL ROLE core_sync`); err != nil {
			return err
		}
		return fn(tx, key)
	})
}

func answer(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func refuse(w http.ResponseWriter, code int, kind, detail string) {
	b := map[string]any{"schemas": []string{errorSchema}, "status": strconv.Itoa(code), "detail": detail}
	if kind != "" {
		b["scimType"] = kind
	}
	answer(w, code, b)
}

type badRequest struct{ kind, detail string }

func (b badRequest) Error() string { return b.detail }

func fail(w http.ResponseWriter, r *http.Request, err error) {
	var bad badRequest
	if errors.As(err, &bad) {
		refuse(w, http.StatusBadRequest, bad.kind, bad.detail)
		return
	}
	// The same kinds as everywhere else, in the words a directory expects.
	switch rpcerr.Of(err) {
	case rpcerr.NotFound:
		refuse(w, http.StatusNotFound, "", "not found")
	case rpcerr.BadKey:
		refuse(w, http.StatusUnauthorized, "", "the key is not valid")
	case rpcerr.Taken:
		refuse(w, http.StatusConflict, "uniqueness", "that name or address is already in use")
	case rpcerr.InUse:
		refuse(w, http.StatusConflict, "mutability", "an ethical wall uses this group")
	case rpcerr.Invalid:
		refuse(w, http.StatusBadRequest, "invalidValue", "a value is not allowed for this firm")
	default:
		slog.ErrorContext(r.Context(), "user sync failed", "route", chi.RouteContext(r.Context()).RoutePattern(), "pg_code", rpcerr.Code(err))
		refuse(w, http.StatusInternalServerError, "", "something went wrong")
	}
}

func page(all []any, total int64, from int) map[string]any {
	if all == nil {
		all = []any{}
	}
	return map[string]any{"schemas": []string{listSchema}, "totalResults": total, "itemsPerPage": len(all), "startIndex": from, "Resources": all}
}

var filter = regexp.MustCompile(`(?i)^\s*([a-z.]+)\s+eq\s+"((?:[^"\\]|\\.)*)"\s*$`)

// asked reads the one kind of filter directories send: something equals a text.
func asked(r *http.Request, known ...string) (field, value string, skip, limit int, err error) {
	skip, limit = 0, 100
	if v := r.URL.Query().Get("startIndex"); v != "" {
		n, bad := strconv.Atoi(v)
		if bad != nil {
			return "", "", 0, 0, badRequest{"invalidValue", "startIndex is not a number"}
		}
		skip = max(0, min(n-1, 1<<30))
	}
	if v := r.URL.Query().Get("count"); v != "" {
		n, bad := strconv.Atoi(v)
		if bad != nil {
			return "", "", 0, 0, badRequest{"invalidValue", "count is not a number"}
		}
		limit = max(0, min(n, pageMost))
	}
	f := r.URL.Query().Get("filter")
	if f == "" {
		return "", "", skip, limit, nil
	}
	m := filter.FindStringSubmatch(f)
	if m == nil || json.Unmarshal([]byte(`"`+m[2]+`"`), &value) != nil {
		return "", "", 0, 0, badRequest{"invalidFilter", "only filters such as userName eq \"a@b.c\" are supported"}
	}
	for _, k := range known {
		if strings.EqualFold(k, m[1]) {
			return k, value, skip, limit, nil
		}
	}
	return "", "", 0, 0, badRequest{"invalidFilter", "this field cannot be filtered"}
}

func id(r *http.Request) (uuid.UUID, error) {
	v, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return v, pgx.ErrNoRows
	}
	return v, nil
}

func read(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		return badRequest{"invalidSyntax", "the body is not valid"}
	}
	return nil
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type user struct {
	id                    uuid.UUID
	external, email, name string
	active                bool
}

func (u user) json() any {
	return map[string]any{"schemas": []string{userSchema}, "id": u.id, "externalId": u.external, "userName": u.email, "displayName": u.name, "name": map[string]any{"formatted": u.name},
		"active": u.active, "emails": []any{map[string]any{"value": u.email, "type": "work", "primary": true}}, "meta": map[string]any{"resourceType": "User"}}
}

// check refuses what our own forms refuse.
func (u *user) check() error {
	u.email, u.name, u.external = strings.ToLower(strings.TrimSpace(u.email)), strings.TrimSpace(u.name), strings.TrimSpace(u.external)
	a, err := mail.ParseAddress(u.email)
	if err != nil || a.Address != u.email || len(u.email) > 254 {
		return badRequest{"invalidValue", "userName must be an email address"}
	}
	if len([]rune(u.name)) > 100 || len(u.external) > 200 || strings.ContainsRune(u.name+u.external, 0) {
		return badRequest{"invalidValue", "a name or externalId is too long"}
	}
	return nil
}

func (h *Handler) users(r *http.Request, tx pgx.Tx, key []byte, one *uuid.UUID, email, external string, skip, limit int) (all []user, total int64, err error) {
	rows, err := listPeople(r.Context(), tx, one, orNil(email), orNil(external), skip, limit)
	if err != nil {
		return nil, 0, err
	}
	all, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (u user, err error) {
		return u, row.Scan(&u.id, &u.external, &u.email, &u.name, &u.active, &total)
	})
	return all, total, err
}

func (h *Handler) oneUser(r *http.Request, tx pgx.Tx, key []byte, who uuid.UUID) (user, error) {
	all, _, err := h.users(r, tx, key, &who, "", "", 0, 1)
	if err != nil || len(all) == 0 {
		return user{}, errors.Join(err, pgx.ErrNoRows)
	}
	return all[0], nil
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	field, value, skip, limit, err := asked(r, "userName", "externalId", "emails.value")
	if err != nil {
		fail(w, r, err)
		return
	}
	email, external := value, ""
	if field == "externalId" {
		email, external = "", value
	}
	var out []any
	var total int64
	if field == "" || value != "" {
		err = h.do(r, func(tx pgx.Tx, key []byte) error {
			all, n, err := h.users(r, tx, key, nil, email, external, skip, limit)
			for _, u := range all {
				out = append(out, u.json())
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

func (h *Handler) getUser(w http.ResponseWriter, r *http.Request) {
	who, err := id(r)
	var u user
	if err == nil {
		err = h.do(r, func(tx pgx.Tx, key []byte) (err error) { u, err = h.oneUser(r, tx, key, who); return err })
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, u.json())
}

// truth accepts true, "True" and "False", because directories send all of them.
type truth bool

func (t *truth) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseBool(strings.ToLower(strings.Trim(string(b), `"`)))
	*t = truth(v)
	return err
}

type names struct{ Formatted, GivenName, FamilyName string }

func (n names) full() string {
	if n.Formatted != "" {
		return n.Formatted
	}
	return strings.TrimSpace(n.GivenName + " " + n.FamilyName)
}

type userBody struct {
	UserName, ExternalID, DisplayName string
	Name                              names
	Active                            *truth
	Emails                            []struct {
		Value   string
		Primary truth
	}
}

func (b userBody) user() user {
	u := user{external: b.ExternalID, email: b.UserName, name: b.DisplayName, active: b.Active == nil || bool(*b.Active)}
	if u.name == "" {
		u.name = b.Name.full()
	}
	if _, err := mail.ParseAddress(strings.TrimSpace(u.email)); err != nil { // some directories use a short login name
		for _, e := range b.Emails {
			if bool(e.Primary) || len(b.Emails) == 1 {
				u.email = e.Value
			}
		}
	}
	return u
}

func (h *Handler) store(r *http.Request, tx pgx.Tx, key []byte, who *uuid.UUID, u *user) error {
	if err := u.check(); err != nil {
		return err
	}
	var err error
	u.id, err = savePerson(r.Context(), tx, who, u.external, u.email, u.name, u.active)
	return err
}

func (h *Handler) saveUser(w http.ResponseWriter, r *http.Request) {
	var who *uuid.UUID
	code := http.StatusCreated
	if r.Method == http.MethodPut {
		v, err := id(r)
		if err != nil {
			fail(w, r, err)
			return
		}
		who, code = &v, http.StatusOK
	}
	var b userBody
	if err := read(r, &b); err != nil {
		fail(w, r, err)
		return
	}
	u := b.user()
	if err := h.do(r, func(tx pgx.Tx, key []byte) error { return h.store(r, tx, key, who, &u) }); err != nil {
		fail(w, r, err)
		return
	}
	answer(w, code, u.json())
}

type patch struct {
	Operations []struct {
		Op, Path string
		Value    json.RawMessage
	}
}

func text(v json.RawMessage) (s string, err error) {
	if json.Unmarshal(v, &s) != nil {
		return "", badRequest{"invalidValue", "a text was expected"}
	}
	return s, nil
}

// set changes one field by its path. Fields we do not keep are passed over, as the
// standard allows, because directories send many.
func (u *user) set(path string, v json.RawMessage) (err error) {
	switch strings.ToLower(path) {
	case "active":
		var t truth
		if json.Unmarshal(v, &t) != nil {
			return badRequest{"invalidValue", "active is true or false"}
		}
		u.active = bool(t)
	case "username", `emails[type eq "work"].value`:
		u.email, err = text(v)
	case "displayname", "name.formatted":
		u.name, err = text(v)
	case "externalid":
		u.external, err = text(v)
	case "name":
		var n names
		if json.Unmarshal(v, &n) != nil {
			return badRequest{"invalidValue", "a name was expected"}
		}
		if full := n.full(); full != "" {
			u.name = full
		}
	}
	return err
}

func (h *Handler) patchUser(w http.ResponseWriter, r *http.Request) {
	who, err := id(r)
	var p patch
	if err == nil {
		err = read(r, &p)
	}
	var u user
	if err == nil {
		err = h.do(r, func(tx pgx.Tx, key []byte) (err error) {
			if u, err = h.oneUser(r, tx, key, who); err != nil {
				return err
			}
			for _, o := range p.Operations {
				fields := map[string]json.RawMessage{o.Path: o.Value}
				switch op := strings.ToLower(o.Op); {
				case op == "remove":
					if strings.EqualFold(o.Path, "externalId") {
						u.external = ""
					}
					continue
				case op != "add" && op != "replace":
					return badRequest{"invalidSyntax", "unknown operation"}
				case o.Path == "":
					if fields = nil; json.Unmarshal(o.Value, &fields) != nil {
						return badRequest{"invalidValue", "an object was expected"}
					}
				}
				for path, v := range fields {
					if err := u.set(path, v); err != nil {
						return err
					}
				}
			}
			return h.store(r, tx, key, &who, &u)
		})
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	answer(w, http.StatusOK, u.json())
}

// removeUser deactivates. The person's work and the activity log still name them.
func (h *Handler) removeUser(w http.ResponseWriter, r *http.Request) {
	who, err := id(r)
	if err == nil {
		err = h.do(r, func(tx pgx.Tx, key []byte) error {
			u, err := h.oneUser(r, tx, key, who)
			if err != nil {
				return err
			}
			u.active = false
			return h.store(r, tx, key, &who, &u)
		})
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
