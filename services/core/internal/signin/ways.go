package signin

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Logins with a meaning of their own. Every other name is one firm's own login.
const (
	Main      = "main"      // a password alone, and firms from before the choice
	Code      = "code"      // a password and a code from an app, which that login always asks for
	Microsoft = "microsoft" // any company's Microsoft account; its tenant says whose
	Google    = "google"    // any Google account; its Workspace says whose
)

// tenantHere stands in Microsoft's documents where a token names the tenant.
const tenantHere = "{tenantid}"

var tenant = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// claims is what we read of an identity token whose signature was checked.
type claims struct {
	Email      string `json:"email"`
	Verified   bool   `json:"email_verified"`
	Username   string `json:"preferred_username"`
	Tenant     string `json:"tid"`
	Workspace  string `json:"hd"`
	Identities []struct {
		Provider string `json:"providerName"`
	} `json:"identities"`
}

// who says which address a login proved, and for Microsoft and Google whose company
// vouches for it. The database compares that with what our staff entered.
func (l *login) who(id *oidc.IDToken) (email, proof string, err error) {
	var c claims
	if err := id.Claims(&c); err != nil {
		return "", "", errors.New("identity token not readable")
	}
	switch l.Name {
	case Microsoft:
		// One address serves every tenant, so the library cannot check who issued it.
		if !tenant.MatchString(c.Tenant) || id.Issuer != strings.Replace(l.issuers(), tenantHere, c.Tenant, 1) {
			return "", "", errors.New("the token does not name its own tenant")
		}
		if email = c.Email; email == "" {
			email = c.Username
		}
		if !strings.Contains(email, "@") {
			return "", "", errors.New("no address in the token")
		}
		return email, c.Tenant, nil // the tenant's admin decides who has which address
	case Google:
		proof = strings.ToLower(c.Workspace)
		if proof == "" && strings.HasSuffix(strings.ToLower(c.Email), "@gmail.com") {
			proof = "gmail.com" // Google itself runs these addresses
		}
	}
	if !c.Verified {
		return "", "", errors.New("email not verified by the firm")
	}
	// A service that stands in front of several logins must say which one was used. The
	// person's browser carries our wish there, so it could have been changed on the way.
	if l.IDP == "COGNITO" && len(c.Identities) != 0 || l.IDP != "" && l.IDP != "COGNITO" && (len(c.Identities) != 1 || c.Identities[0].Provider != l.IDP) {
		return "", "", errors.New("another login was used than the one we sent them to")
	}
	return c.Email, proof, nil
}

// issuers is what Microsoft's own description says, with a gap for the tenant.
func (l *login) issuers() string {
	return strings.Replace(l.Issuer, "/organizations/", "/"+tenantHere+"/", 1)
}

// Ways tells the sign-in page which buttons to show. It says nothing about firms.
func (h *Handler) Ways(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{Microsoft: h.logins[Microsoft] != nil, Google: h.logins[Google] != nil})
}
