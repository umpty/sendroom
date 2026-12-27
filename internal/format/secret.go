// Package format is what sendroom sends: secrets, links, and files sealed as age files. docs/format.md describes it.
package format

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"

	"filippo.io/age"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/unicode/norm"
)

const (
	secretBytes = 32
	idBytes     = 16
	labelKey    = "sendroom/v1/identity"
	labelAccess = "sendroom/v1/access"
	labelLink   = "sendroom/v1/link"
	labelSalt   = "sendroom/v1/password"

	scryptCost   = 1 << 17
	scryptBlocks = 8
)

// ErrSecret says that a text is not a secret of the right length.
var ErrSecret = errors.New("not a secret")

// Secret is the random part of a link that the server never sees.
type Secret [secretBytes]byte

// Room is what follows from a secret: the key that opens what is sealed, and the proofs for the server. None of them says
// anything about the others.
type Room struct {
	// Link shows that somebody has the link. The password is not in it, so the server knows who may try one.
	Link string
	// Access shows that somebody has the link and its password.
	Access string
	// Identity is the private key as age writes it.
	Identity string
}

func encoding() *base32.Encoding {
	return base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)
}

// Encode writes bytes in small letters and digits, which no program breaks a link at.
func Encode(data []byte) string { return encoding().EncodeToString(data) }

// Decode reads what Encode wrote, and forgives capitals. Every text has one meaning, and every meaning one text.
func Decode(text string, length int) ([]byte, error) {
	text = strings.ToLower(text)

	data, err := encoding().DecodeString(text)
	if err != nil || len(data) != length || Encode(data) != text {
		return nil, ErrSecret
	}

	return data, nil
}

// NewSecret makes a secret from the randomness of the system.
func NewSecret() Secret {
	var secret Secret

	_, _ = rand.Read(secret[:]) // it never fails, it ends the program

	return secret
}

// NewID makes the name of a transfer or a request.
func NewID() string { return Encode(NewSecret().bytes()[:idBytes]) }

// ValidID tells whether a text can be the name of a transfer or a request.
func ValidID(text string) bool {
	data, err := Decode(text, idBytes)

	return err == nil && Encode(data) == text
}

// ParseSecret reads a secret from a text.
func ParseSecret(text string) (Secret, error) {
	data, err := Decode(text, secretBytes)
	if err != nil {
		return Secret{}, err
	}

	return Secret(data), nil
}

func (s Secret) bytes() []byte { return s[:] }

// Text is the secret as it stands in a link.
func (s Secret) Text() string { return Encode(s[:]) }

// Room derives the key and the proof. An empty password means that there is none.
func (s Secret) Room(password string) (*Room, error) {
	material := s[:]

	if password != "" {
		stretched, err := scrypt.Key(norm.NFC.Bytes([]byte(password)), append([]byte(labelSalt), s[:]...), scryptCost, scryptBlocks, 1, secretBytes)
		if err != nil {
			return nil, fmt.Errorf("password: %w", err)
		}

		material = append(s.bytes(), stretched...)
	}

	var derived [3][]byte

	for index, from := range []struct {
		material []byte
		label    string
	}{{s[:], labelLink}, {material, labelAccess}, {material, labelKey}} {
		key, err := hkdf.Key(sha256.New, from.material, nil, from.label, secretBytes)
		if err != nil {
			return nil, fmt.Errorf("key: %w", err)
		}

		derived[index] = key
	}

	return &Room{Link: Encode(derived[0]), Access: Encode(derived[1]), Identity: identityText(derived[2])}, nil
}

// Proof is what a receiver shows the server.
func (r *Room) Proof() string { return r.Link + "." + r.Access }

// Key returns the private key.
func (r *Room) Key() (*age.HybridIdentity, error) { return parseIdentity(r.Identity) }

func parseIdentity(text string) (*age.HybridIdentity, error) {
	identity, err := age.ParseHybridIdentity(text)
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}

	return identity, nil
}
