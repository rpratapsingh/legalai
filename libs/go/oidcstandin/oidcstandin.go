// Package oidcstandin pretends to be a login service, for tests and local
// development. It believes whatever is typed into it. Never part of a service.
package oidcstandin

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Login is one pretended service.
type Login struct {
	Title    string
	URL      string // where Handler answers
	Issuer   string // what the description says; {tenantid} stays, as at Microsoft
	ClientID string
	Fields   []string // the claims a person may type in

	key   *rsa.PrivateKey
	mu    sync.Mutex
	codes map[string]map[string]any
	// Change lets a test spoil a token before it is signed.
	Change func(claims map[string]any)
}

func enc(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }

var page = template.Must(template.New("").Parse(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Title}}</title>
<body style="font:15px sans-serif;max-width:340px;margin:60px auto;padding:0 20px"><h1 style="font-size:20px">{{.Title}}</h1><p>A stand-in for local use. It believes what you type.</p>
<form method="post">{{range .Fields}}<label style="display:block;margin:10px 0">{{.}}<br><input name="{{.}}" style="width:100%;padding:8px;box-sizing:border-box"></label>{{end}}<button style="padding:9px 14px">Sign in</button></form>`))

func (l *Login) Handler() http.Handler {
	l.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	l.codes = map[string]map[string]any{}
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	m := http.NewServeMux()
	m.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"issuer": l.Issuer, "authorization_endpoint": l.URL + "/authorize", "token_endpoint": l.URL + "/token", "jwks_uri": l.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	m.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "1", "n": base64.RawURLEncoding.EncodeToString(l.key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(l.key.E)).Bytes())}}})
	})
	m.HandleFunc("GET /authorize", func(w http.ResponseWriter, _ *http.Request) { _ = page.Execute(w, l) })
	m.HandleFunc("POST /authorize", func(w http.ResponseWriter, r *http.Request) {
		q, c := r.URL.Query(), map[string]any{"email_verified": true, "nonce": r.URL.Query().Get("nonce")}
		for _, f := range l.Fields {
			if v := strings.TrimSpace(r.PostFormValue(f)); v != "" {
				c[f] = v
			}
		}
		code := rand.Text()
		l.mu.Lock()
		l.codes[code] = c
		l.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code="+code+"&state="+q.Get("state"), http.StatusSeeOther)
	})
	m.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		c := l.codes[r.PostFormValue("code")]
		delete(l.codes, r.PostFormValue("code"))
		l.mu.Unlock()
		if c == nil {
			http.Error(w, "unknown code", http.StatusBadRequest)
			return
		}
		tid, _ := c["tid"].(string)
		c["iss"], c["aud"], c["sub"], c["iat"], c["exp"] = strings.ReplaceAll(l.Issuer, "{tenantid}", tid), l.ClientID, "1", time.Now().Unix(), time.Now().Add(time.Hour).Unix()
		if l.Change != nil {
			l.Change(c)
		}
		part := enc(map[string]string{"alg": "RS256", "kid": "1"}) + "." + enc(c)
		sum := sha256.Sum256([]byte(part))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, l.key, crypto.SHA256, sum[:])
		reply(w, map[string]any{"access_token": "none", "token_type": "Bearer", "id_token": part + "." + base64.RawURLEncoding.EncodeToString(sig)})
	})
	return m
}
