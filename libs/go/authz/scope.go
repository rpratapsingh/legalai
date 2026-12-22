// Package authz carries who is asking. Core signs a short-lived token after
// checking the session; every other service verifies it before doing any work.
package authz

import (
	"crypto/ed25519"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	// Header is set by the gateway and stripped from anything a caller sends.
	Header   = "X-LegalAI-Scope"
	issuer   = "legalai-core"
	audience = "legalai-internal"
	lifetime = 60 * time.Second
)

// AccessScope is the verified identity behind a request. Its fields are private
// so that other packages cannot build one by hand.
type AccessScope struct {
	firmID, personID uuid.UUID
	token            string // as signed by core, to pass on to another service
}

func (s AccessScope) FirmID() uuid.UUID   { return s.firmID }
func (s AccessScope) PersonID() uuid.UUID { return s.personID }
func (s AccessScope) Valid() bool         { return s.firmID != uuid.Nil && s.personID != uuid.Nil }

// reviewer marks one of our own lawyers, who checks public law. It is a role of
// its own: whoever has it can reach nothing that belongs to a firm.
const reviewer = "reviewer"

type claims struct {
	Firm uuid.UUID `json:"firm"`
	Role string    `json:"role,omitempty"`
	jwt.RegisteredClaims
}

// Issue signs a scope. Only core holds the private key.
func Issue(key ed25519.PrivateKey, firmID, personID uuid.UUID, now time.Time) (string, error) {
	return issue(key, firmID, personID, "", now)
}

// IssueReviewer signs the identity of a reviewer, which Verify refuses.
func IssueReviewer(key ed25519.PrivateKey, firmID, personID uuid.UUID, now time.Time) (string, error) {
	return issue(key, firmID, personID, reviewer, now)
}

func issue(key ed25519.PrivateKey, firmID, personID uuid.UUID, role string, now time.Time) (string, error) {
	if firmID == uuid.Nil || personID == uuid.Nil {
		return "", errors.New("authz: firm and person are required")
	}
	return jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{firmID, role, jwt.RegisteredClaims{
		Issuer: issuer, Audience: jwt.ClaimStrings{audience}, Subject: personID.String(),
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(lifetime)),
	}}).SignedString(key)
}

// ErrReviewer means the token is good and belongs to a reviewer.
var ErrReviewer = errors.New("authz: a reviewer has no access to a firm's work")

// Verify is the way to obtain an AccessScope for a firm's work. It refuses a
// reviewer, so a service has to ask for one on purpose.
func Verify(key ed25519.PublicKey, token string) (AccessScope, error) {
	s, role, err := verify(key, token)
	if err == nil && role != "" {
		return AccessScope{}, ErrReviewer
	}
	return s, err
}

func verify(key ed25519.PublicKey, token string) (AccessScope, string, error) {
	var c claims
	_, err := jwt.ParseWithClaims(token, &c, func(*jwt.Token) (any, error) { return key, nil },
		jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(issuer), jwt.WithAudience(audience),
		jwt.WithExpirationRequired(), jwt.WithLeeway(2*time.Second))
	if err != nil {
		return AccessScope{}, "", err
	}
	person, err := uuid.Parse(c.Subject)
	if err != nil {
		return AccessScope{}, "", err
	}
	s := AccessScope{c.Firm, person, token}
	if !s.Valid() {
		return AccessScope{}, "", errors.New("authz: incomplete scope")
	}
	return s, c.Role, nil
}
