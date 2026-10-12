package data

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/pbkdf2"
)

func standardPasswordHash(t *testing.T, password string) string {
	t.Helper()
	const salt = "syntheticSalt16"
	digest := pbkdf2.Key([]byte(password), []byte(salt), 260000, sha256.Size, sha256.New)
	return "pbkdf2:sha256:260000$" + salt + "$" + hex.EncodeToString(digest)
}

func TestPasswordCodecMatchesExistingPBKDF2Passwords(t *testing.T) {
	codec, err := NewPasswordCodec()
	if err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{"short6", strings.Repeat("p", 100)} {
		t.Run("length-"+strconv.Itoa(len(password)), func(t *testing.T) {
			hash := standardPasswordHash(t, password)
			if !codec.Matches(hash, password) || codec.Matches(hash, "wrong") {
				t.Fatal("stored password verification failed")
			}
		})
	}
}

func TestPasswordCodecRejectsMalformedAndOtherAlgorithmsOrParameters(t *testing.T) {
	codec, err := NewPasswordCodec()
	if err != nil {
		t.Fatal(err)
	}
	shaDigest := strings.Repeat("0", 64)
	for index, hash := range []string{
		"", "malformed", "$2a$10$" + strings.Repeat("a", 53),
		"pbkdf2:sha256:260000$salt$", "pbkdf2:sha256:260000$$" + shaDigest,
		"pbkdf2:sha256:260000$salt$" + strings.Repeat("z", 64),
		"pbkdf2:sha1:260000$salt$" + shaDigest, "pbkdf2:sha256:0$salt$" + shaDigest,
		"pbkdf2:sha256:-1$salt$" + shaDigest, "pbkdf2:sha256:2000001$salt$" + shaDigest,
		"pbkdf2:sha256:600000$salt$" + shaDigest, "pbkdf2:sha256:260001$salt$" + shaDigest,
		"pbkdf2:sha256:260000$" + strings.Repeat("s", 129) + "$" + shaDigest,
		"pbkdf2:sha256:260000$salt$" + shaDigest + "$extra",
		"scrypt:32768:8:1$salt$" + strings.Repeat("0", 128),
	} {
		if codec.Matches(hash, "short6") {
			t.Fatalf("invalid stored encoding %d was accepted", index)
		}
	}
}

func TestPasswordCodecGeneratesRandomSaltAndFixedPBKDF2Parameters(t *testing.T) {
	codec, err := NewPasswordCodec()
	if err != nil {
		t.Fatal(err)
	}
	password := strings.Repeat("p", 100)
	first, err := codec.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := codec.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	for _, encoded := range []string{first, second} {
		parts := strings.Split(encoded, "$")
		if len(parts) != 3 || parts[0] != "pbkdf2:sha256:260000" {
			t.Fatal("new password used the wrong encoding or cost")
		}
		salt, err := hex.DecodeString(parts[1])
		if err != nil || len(salt) != 16 || len(parts[1]) != 32 || len(parts[2]) != 64 || !codec.Matches(encoded, password) {
			t.Fatal("new password salt, digest or verification is invalid")
		}
	}
	if first == second || strings.Split(first, "$")[1] == strings.Split(second, "$")[1] {
		t.Fatal("hashing reused the salt for the same password")
	}
	if codec.Matches("", "poncis-identity-dummy") {
		t.Fatal("dummy password comparison authenticated a missing credential")
	}
}

func TestSessionCodecTokenFormatAndSecretOwnership(t *testing.T) {
	secret := bytes.Repeat([]byte{7}, 32)
	tokens, err := NewSessionCodec(secret)
	if err != nil {
		t.Fatal(err)
	}
	first, digest, err := tokens.Mint()
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := tokens.Mint()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil || len(first) != 43 || len(raw) != 32 || len(digest) != 32 || first == second || !bytes.Equal(digest, tokens.Digest(first)) {
		t.Fatal("token entropy, wire format or digest changed")
	}
	secret[0] = 9
	if !bytes.Equal(digest, tokens.Digest(first)) {
		t.Fatal("caller changed codec secret after construction")
	}
	if _, err := NewSessionCodec(secret[:31]); err == nil {
		t.Fatal("short signing secret accepted")
	}
}
