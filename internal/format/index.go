package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"filippo.io/age"
)

const (
	// Version is the version of the format.
	Version = 1
	// MostFiles is how many files one transfer can have.
	MostFiles = 10000
	// longestPath is how long a name with its directories can be, in bytes.
	longestPath  = 1024
	longestTitle = 200
	// Reserved is how the directory begins in which a download arrives. Nothing in a transfer can have such a name.
	Reserved     = ".sendroom-"
	largestTotal = math.MaxInt64 / 4
)

// The reasons to refuse a list of files or a card.
var (
	ErrNewer  = errors.New("this was made by a newer version of sendroom")
	ErrDamage = errors.New("the data is damaged")
	ErrName   = errors.New("a name that is not allowed")
	ErrMany   = fmt.Errorf("too many files, at most %d fit into one transfer", MostFiles)
	ErrLong   = errors.New("the names of the files are too long together")
	ErrBig    = errors.New("too large")
	ErrTitle  = fmt.Errorf("a title has at most %d characters, without line breaks", longestTitle)
)

// File is a file in a transfer.
type File struct {
	// Path is the name, with directories separated by slashes.
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Modified is when the file was changed for the last time.
	Modified time.Time `json:"modified,omitzero"`
}

// Index is the list of the files in a transfer. The files follow each other in the content, in this order.
type Index struct {
	Version int       `json:"version"`
	Created time.Time `json:"created"`
	// Identity is the private key of the content, so that nobody can put another content behind the list.
	Identity string `json:"identity"`
	Files    []File `json:"files"`
}

// Card is what the holder of a request link gets to know.
type Card struct {
	Version   int    `json:"version"`
	Recipient string `json:"recipient"`
	Title     string `json:"title,omitempty"`
}

// NewIndex checks the files and makes a key for the content.
func NewIndex(files []File, now time.Time) (*Index, error) {
	identity, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}

	index := &Index{Version: Version, Created: now.UTC().Truncate(time.Second), Identity: identity.String(), Files: files}

	err = index.check()

	return index, err
}

// Total is how many bytes the files have together.
func (i *Index) Total() int64 {
	var total int64
	for _, file := range i.Files {
		total += file.Size
	}

	return total
}

// Key is the private key of the content.
func (i *Index) Key() (*age.HybridIdentity, error) { return parseIdentity(i.Identity) }

func (i *Index) check() error {
	if len(i.Files) == 0 {
		return ErrDamage
	}

	if len(i.Files) > MostFiles {
		return ErrMany
	}

	var total int64

	seen := make(map[string]bool, len(i.Files))
	for _, file := range i.Files {
		if err := CheckPath(file.Path); err != nil {
			return err
		}

		if seen[file.Path] {
			return fmt.Errorf("%w: %q is there twice", ErrName, file.Path)
		}

		if file.Size < 0 || file.Size > largestTotal-total {
			return ErrBig
		}

		seen[file.Path] = true
		total += file.Size
	}

	return nil
}

// CheckPath refuses names that lead out of a directory or that no system can show.
func CheckPath(name string) error {
	start := []rune(name)
	reserved := strings.EqualFold(string(start[:min(len(start), len(Reserved))]), Reserved)
	shown := len(name) <= longestPath && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)

	// Nothing that is empty between two slashes, so no slash at the start or the end either.
	inside := !strings.Contains(name, `\`) && !slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool {
		return part == "" || part == "." || part == ".."
	})

	if reserved || !shown || !inside {
		return fmt.Errorf("%w: %q", ErrName, name)
	}

	return nil
}

// Seal makes an age file of the list. Its length tells nothing but a rough size.
func (i *Index) Seal(recipient *age.HybridRecipient) ([]byte, error) {
	text, err := json.Marshal(i)
	if err != nil {
		return nil, fmt.Errorf("list of files: %w", err)
	}

	if len(text) > LargestIndex {
		return nil, ErrLong
	}

	return SealAll(recipient, padText(text, paddedIndex(len(text))))
}

// OpenIndex reads the list of files.
func OpenIndex(sealed io.Reader, identity age.Identity) (*Index, error) {
	index := &Index{}
	if err := openJSON(sealed, identity, LargestIndex, index, &index.Version); err != nil {
		return nil, err
	}

	if _, err := index.Key(); err != nil {
		return nil, ErrDamage
	}

	err := index.check()

	return index, err
}

// Seal makes an age file of the card.
func (c *Card) Seal(recipient *age.HybridRecipient) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}

	text, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("card: %w", err)
	}

	return SealAll(recipient, padText(text, cardBytes))
}

// OpenCard reads the card of a request.
func OpenCard(sealed io.Reader, identity age.Identity) (*Card, *age.HybridRecipient, error) {
	card := &Card{}
	if err := openJSON(sealed, identity, cardBytes, card, &card.Version); err != nil {
		return nil, nil, err
	}

	recipient, err := age.ParseHybridRecipient(card.Recipient)
	if err != nil {
		return nil, nil, ErrDamage
	}

	err = card.check()

	return card, recipient, err
}

func (c *Card) check() error {
	if utf8.RuneCountInString(c.Title) > longestTitle || !utf8.ValidString(c.Title) || strings.ContainsFunc(c.Title, unicode.IsControl) {
		return ErrTitle
	}

	return nil
}

func openJSON(sealed io.Reader, identity age.Identity, largest int64, into any, version *int) error {
	plain, err := age.Decrypt(sealed, identity)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDamage, err)
	}

	text, err := io.ReadAll(io.LimitReader(plain, largest+1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDamage, err)
	}

	if int64(len(text)) > largest {
		return ErrBig
	}

	if err := json.Unmarshal(text, into); err != nil {
		return ErrDamage
	}

	if *version != Version {
		return ErrNewer
	}

	return nil
}

func padText(text []byte, size int) []byte {
	return append(text, bytes.Repeat([]byte(" "), max(size-len(text), 0))...)
}
