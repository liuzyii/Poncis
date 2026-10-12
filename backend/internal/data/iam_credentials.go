package data

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

// PasswordCodec owns the password algorithm. The dummy hash exists so that an absent or unusable
// credential still pays for one comparison.
type PasswordCodec struct{ dummyHash string }
type SessionCodec struct{ secret []byte }

const pbkdf2Iterations = 260000

func NewPasswordCodec() (*PasswordCodec, error) {
	codec := &PasswordCodec{}
	dummy, err := codec.Hash("poncis-identity-dummy")
	if err != nil {
		return nil, err
	}
	codec.dummyHash = dummy
	return codec, nil
}

func (p *PasswordCodec) Hash(password string) (string, error) {
	var rawSalt [16]byte
	if _, err := rand.Read(rawSalt[:]); err != nil {
		return "", err
	}
	salt := hex.EncodeToString(rawSalt[:])
	digest := pbkdf2.Key([]byte(password), []byte(salt), pbkdf2Iterations, sha256.Size, sha256.New)
	return "pbkdf2:sha256:" + strconv.Itoa(pbkdf2Iterations) + "$" + salt + "$" + hex.EncodeToString(digest), nil
}

// Matches accepts only the fixed PBKDF2-SHA256 parameters used for stored passwords.
// Unsupported or malformed hashes pay for the same algorithm's dummy comparison.
func (p *PasswordCodec) Matches(hash string, password string) bool {
	salt, expected, usable := passwordEncoding(hash)
	if !usable {
		salt, expected, _ = passwordEncoding(p.dummyHash)
	}
	actual := pbkdf2.Key([]byte(password), []byte(salt), pbkdf2Iterations, sha256.Size, sha256.New)
	return subtle.ConstantTimeCompare(actual, expected) == 1 && usable
}

func passwordEncoding(hash string) (salt string, digest []byte, valid bool) {
	if len(hash) > 512 {
		return "", nil, false
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 3 || parts[0] != "pbkdf2:sha256:"+strconv.Itoa(pbkdf2Iterations) ||
		len(parts[1]) == 0 || len(parts[1]) > 128 || len(parts[2]) != sha256.Size*2 {
		return "", nil, false
	}
	digest, err := hex.DecodeString(parts[2])
	return parts[1], digest, err == nil
}

func NewSessionCodec(secret []byte) (*SessionCodec, error) {
	if len(secret) < 32 {
		return nil, errors.New("session secret requires at least 32 bytes")
	}
	return &SessionCodec{secret: append([]byte(nil), secret...)}, nil
}

// Mint returns one raw token and the digest that is stored in its place.
func (s *SessionCodec) Mint() (string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, s.Digest(token), nil
}

// Digest is the stored form of a token: only the digest ever reaches the database.
func (s *SessionCodec) Digest(token string) []byte {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(token))
	return mac.Sum(nil)
}
