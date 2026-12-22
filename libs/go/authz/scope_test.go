package authz

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestScopeToken(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, otherKey, _ := ed25519.GenerateKey(nil)
	firm, person := uuid.New(), uuid.New()
	good, err := Issue(key, firm, person, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Verify(pub, good)
	if err != nil || s.FirmID() != firm || s.PersonID() != person {
		t.Fatalf("valid token rejected or changed: %v %v", s, err)
	}
	expired, _ := Issue(key, firm, person, time.Now().Add(-5*time.Minute))
	forged, _ := Issue(otherKey, firm, person, time.Now())
	for name, token := range map[string]string{
		"expired": expired, "signed by someone else": forged, "empty": "", "altered": good[:len(good)-4] + "AAAA",
		"no signature": "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0.",
	} {
		if _, err := Verify(pub, token); err == nil {
			t.Errorf("%s token was accepted", name)
		}
	}
	if (AccessScope{}).Valid() {
		t.Error("an empty scope must not be valid")
	}
}
