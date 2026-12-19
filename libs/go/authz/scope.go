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
	firmID, userID uuid.UUID
	token          string // as signed by core, to pass on to another service
}

func (s AccessScope) FirmID() uuid.UUID { return s.firmID }
func (s AccessScope) UserID() uuid.UUID { return s.userID }
func (s AccessScope) Valid() bool       { return s.firmID != uuid.Nil && s.userID != uuid.Nil }

type claims struct {
	Firm uuid.UUID `json:"firm"`
	jwt.RegisteredClaims
}

// Issue signs a scope. Only core holds the private key.
func Issue(key ed25519.PrivateKey, firmID, userID uuid.UUID, now time.Time) (string, error) {
	if firmID == uuid.Nil || userID == uuid.Nil {
		return "", errors.New("authz: firm and user are required")
	}
	return jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{firmID, jwt.RegisteredClaims{
		Issuer: issuer, Audience: jwt.ClaimStrings{audience}, Subject: userID.String(),
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(lifetime)),
	}}).SignedString(key)
}

// Verify is the only way to obtain an AccessScope.
func Verify(key ed25519.PublicKey, token string) (AccessScope, error) {
	var c claims
	_, err := jwt.ParseWithClaims(token, &c, func(*jwt.Token) (any, error) { return key, nil },
		jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(issuer), jwt.WithAudience(audience),
		jwt.WithExpirationRequired(), jwt.WithLeeway(2*time.Second))
	if err != nil {
		return AccessScope{}, err
	}
	user, err := uuid.Parse(c.Subject)
	if err != nil {
		return AccessScope{}, err
	}
	s := AccessScope{c.Firm, user, token}
	if !s.Valid() {
		return AccessScope{}, errors.New("authz: incomplete scope")
	}
	return s, nil
}
