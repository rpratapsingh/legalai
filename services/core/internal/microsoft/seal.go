package microsoft

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

// Sealer locks what may not be read from the database, a dump or a backup.
type Sealer struct{ with cipher.AEAD }

// NewSealer takes the 32 bytes of MICROSOFT_TOKEN_KEY, in base64. Without one, nothing
// can be sealed, and connecting to Microsoft is off.
func NewSealer(key string) (*Sealer, error) {
	if key == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("MICROSOFT_TOKEN_KEY must be 32 bytes in base64")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	with, err := cipher.NewGCM(block)
	return &Sealer{with}, err
}

// What is sealed for one use, firm and person or file opens for no other.
func bound(use string, firm, whose uuid.UUID) []byte {
	return []byte(use + "/" + firm.String() + "/" + whose.String())
}

func (s *Sealer) seal(use string, firm, whose uuid.UUID, v any) ([]byte, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, s.with.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.with.Seal(nonce, nonce, plain, bound(use, firm, whose)), nil
}

var errSeal = errors.New("microsoft: a stored key does not open")

func (s *Sealer) open(use string, firm, whose uuid.UUID, sealed []byte, into any) error {
	n := s.with.NonceSize()
	if len(sealed) < n {
		return errSeal
	}
	plain, err := s.with.Open(nil, sealed[:n], sealed[n:], bound(use, firm, whose))
	if err != nil || json.Unmarshal(plain, into) != nil {
		return errSeal
	}
	return nil
}
