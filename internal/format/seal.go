package format

import (
	"bytes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"filippo.io/age"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	// ChunkSize is how much of a file is sealed at a time.
	ChunkSize = 64 << 10
	// SealedChunk is how long that is afterwards.
	SealedChunk = ChunkSize + chacha20poly1305.Overhead

	nonceBytes    = 16
	counterOffset = chacha20poly1305.NonceSize - 1 - 8
)

var errSealer = errors.New("the saved key is damaged")

// Sealer seals the chunks of one age file, in any order and again after a restart. The library of age can only write a
// file from its start to its end. The header and the keys come from the library.
//
// Who seals another text with the same number gives both away. The caller has to rule that out.
type Sealer struct {
	header []byte
	key    []byte
	cipher cipher.AEAD
}

// keeper passes a file key on to the recipient and remembers it.
type keeper struct {
	*age.HybridRecipient

	fileKey []byte
}

func (k *keeper) Wrap(fileKey []byte) ([]*age.Stanza, error) {
	k.fileKey = slices.Clone(fileKey)

	stanzas, err := k.HybridRecipient.Wrap(fileKey)
	if err != nil {
		return nil, fmt.Errorf("file key: %w", err)
	}

	return stanzas, nil
}

// WrapWithLabels is what age calls first.
func (k *keeper) WrapWithLabels(fileKey []byte) ([]*age.Stanza, []string, error) {
	k.fileKey = slices.Clone(fileKey)

	stanzas, labels, err := k.HybridRecipient.WrapWithLabels(fileKey)
	if err != nil {
		return nil, nil, fmt.Errorf("file key: %w", err)
	}

	return stanzas, labels, nil
}

// NewSealer starts an age file for a recipient.
func NewSealer(recipient *age.HybridRecipient) (*Sealer, error) {
	var header bytes.Buffer

	keeping := &keeper{HybridRecipient: recipient}

	// The writer would add chunks. It is left alone, so that nothing is ever sealed twice with one number.
	if _, err := age.Encrypt(&header, keeping); err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}

	nonce := header.Bytes()[header.Len()-nonceBytes:]

	key, err := hkdf.Key(sha256.New, keeping.fileKey, nonce, "payload", chacha20poly1305.KeySize)
	if err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}

	return restore(header.Bytes(), key)
}

func restore(header, key []byte) (*Sealer, error) {
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}

	return &Sealer{header: header, key: key, cipher: aead}, nil
}

// Header is the start of the file, before the first chunk.
func (s *Sealer) Header() []byte { return s.header }

// Save returns everything that is needed to go on later. It opens the file, so it is as secret as the link.
func (s *Sealer) Save() []byte { return append(slices.Clone(s.key), s.header...) }

// RestoreSealer goes on with what Save returned.
func RestoreSealer(saved []byte) (*Sealer, error) {
	if len(saved) < chacha20poly1305.KeySize+nonceBytes {
		return nil, errSealer
	}

	return restore(saved[chacha20poly1305.KeySize:], saved[:chacha20poly1305.KeySize])
}

// Place says where a chunk is in its file.
type Place int

const (
	// Inside is any chunk but the last.
	Inside Place = iota
	// Last ends the file.
	Last
)

// Seal appends a sealed chunk to a slice. Every chunk but the last is of ChunkSize.
func (s *Sealer) Seal(to []byte, number uint64, place Place, chunk []byte) []byte {
	var nonce [chacha20poly1305.NonceSize]byte

	binary.BigEndian.PutUint64(nonce[counterOffset:], number)

	if place == Last {
		nonce[len(nonce)-1] = 1
	}

	return s.cipher.Seal(to, nonce[:], chunk, nil) //nolint:gosec // the key is new for each file, so the nonce counts
}

// Size is how long the sealed file is.
func (s *Sealer) Size(plain int64) int64 {
	return int64(len(s.header)) + plain + chacha20poly1305.Overhead*Chunks(plain)
}

// Chunks is in how many chunks a file is sealed. An empty one has one.
func Chunks(plain int64) int64 { return max((plain+ChunkSize-1)/ChunkSize, 1) }

// SealAll seals something small in one go.
func SealAll(recipient *age.HybridRecipient, plain []byte) ([]byte, error) {
	var sealed bytes.Buffer

	writer, err := age.Encrypt(&sealed, recipient)
	if err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}

	if _, err = writer.Write(plain); err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}

	if err = writer.Close(); err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}

	return sealed.Bytes(), nil
}
