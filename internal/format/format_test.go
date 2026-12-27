package format_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/format"
)

const (
	server = "https://send.example.org"
	id     = "abcdefghijklmnopqrstuvwxya"
)

// fixed is a secret whose bytes count up.
func fixed() format.Secret {
	var secret format.Secret
	for index := range secret {
		secret[index] = byte(index)
	}

	return secret
}

func key(t *testing.T) *age.HybridIdentity {
	t.Helper()

	return assert.Must(age.GenerateHybridIdentity())(t)
}

// seal makes an age file with the code under test.
func seal(sealer *format.Sealer, plain []byte) [][]byte {
	pieces := [][]byte{sealer.Header()}

	for number := uint64(0); ; number++ {
		if len(plain) <= format.ChunkSize {
			return append(pieces, sealer.Seal(nil, number, format.Last, plain))
		}

		pieces = append(pieces, sealer.Seal(nil, number, format.Inside, plain[:format.ChunkSize]))
		plain = plain[format.ChunkSize:]
	}
}

func text(size int) []byte {
	return bytes.Repeat([]byte("0123456789abcdefghijklmnopqrstuvwxyz"), size/36+1)[:size]
}

func TestTheLibraryOpensWhatIsSealedInPieces(t *testing.T) {
	t.Parallel()

	identity := key(t)

	for _, size := range []int{0, 1, format.ChunkSize - 1, format.ChunkSize, format.ChunkSize + 1, 3 * format.ChunkSize, 5*format.ChunkSize + 7} {
		sealer := assert.Must(format.NewSealer(identity.Recipient()))(t)
		again := assert.Must(format.RestoreSealer(sealer.Save()))(t)
		plain := text(size)
		sealed := slices.Concat(seal(again, plain)...)

		assert.Equal(t, "size", int64(len(sealed)), sealer.Size(int64(size)))

		opened := assert.Must(io.ReadAll(assert.Must(age.Decrypt(bytes.NewReader(sealed), identity))(t)))(t)
		assert.True(t, "the same text", bytes.Equal(opened, plain))
	}
}

func TestDamageIsNoticed(t *testing.T) {
	t.Parallel()

	identity := key(t)
	sealer := assert.Must(format.NewSealer(identity.Recipient()))(t)
	other := seal(assert.Must(format.NewSealer(identity.Recipient()))(t), text(4*format.ChunkSize))
	pieces := seal(sealer, text(4*format.ChunkSize))
	assert.Equal(t, "pieces", len(pieces), 5)

	changed := slices.Clone(pieces[2])
	changed[100] ^= 1

	for name, pieces := range map[string][][]byte{
		"changed":            {pieces[0], pieces[1], changed, pieces[3], pieces[4]},
		"swapped":            {pieces[0], pieces[2], pieces[1], pieces[3], pieces[4]},
		"missing":            {pieces[0], pieces[1], pieces[3], pieces[4]},
		"without the first":  {pieces[0], pieces[2], pieces[3], pieces[4]},
		"without the last":   {pieces[0], pieces[1], pieces[2], pieces[3]},
		"without all":        {pieces[0]},
		"cut inside":         {pieces[0], pieces[1], pieces[2][:1000]},
		"repeated":           {pieces[0], pieces[1], pieces[1], pieces[2], pieces[3], pieces[4]},
		"the last repeated":  {pieces[0], pieces[1], pieces[2], pieces[3], pieces[4], pieces[4]},
		"more at the end":    {pieces[0], pieces[1], pieces[2], pieces[3], pieces[4], []byte("x")},
		"from another file":  {pieces[0], pieces[1], other[2], pieces[3], pieces[4]},
		"with another start": {other[0], pieces[1], pieces[2], pieces[3], pieces[4]},
	} {
		reader, err := age.Decrypt(bytes.NewReader(slices.Concat(pieces...)), identity)
		if err == nil {
			_, err = io.Copy(io.Discard, reader)
		}

		assert.True(t, name+" is noticed", err != nil)
	}
}

func TestASealerIsRefusedWhenDamaged(t *testing.T) {
	t.Parallel()

	_, err := format.RestoreSealer(make([]byte, 40))
	assert.True(t, "too short", err != nil)
}

func TestLinksSurviveATripThroughText(t *testing.T) {
	t.Parallel()

	for _, link := range []format.Link{
		{Server: server, Kind: format.Transfer, ID: id, Secret: fixed()},
		{Server: server, Kind: format.Transfer, ID: id, Secret: fixed(), Password: true},
		{Server: "http://127.0.0.1:8080", Kind: format.Request, ID: id, Secret: format.NewSecret()},
		{Server: server, Kind: format.Inbox, ID: format.NewID(), Secret: format.NewSecret()},
	} {
		written := link.String()

		for _, form := range []string{written, " " + written + "\n", strings.ToUpper(written[:len(written)-60]) + written[len(written)-60:]} {
			if link.Kind != format.Transfer && form != written {
				continue
			}

			form = strings.Replace(form, "/T/", "/t/", 1)
			read, err := format.ParseLink(form)
			assert.OK(t, err)
			assert.Equal(t, form, *read, link)
		}
	}
}

func TestLinksThatAreNoneAreRefused(t *testing.T) {
	t.Parallel()

	secret := fixed().Text()

	for _, test := range []struct {
		text string
		want error
	}{
		{"", format.ErrLink},
		{"x", format.ErrLink},
		{"ftp://send.example.org/t/" + id + "#k" + secret, format.ErrLink},
		{"https://user@send.example.org/t/" + id + "#k" + secret, format.ErrLink},
		{server + "/t/" + id[1:] + "#k" + secret, format.ErrLink},
		{server + "/t/" + id + "/x#k" + secret, format.ErrLink},
		{server + "/x/" + id + "#k" + secret, format.ErrLink},
		{server + "/" + id + "#k" + secret, format.ErrLink},
		{server + "/t/" + id, format.ErrNoKey},
		{server + "/t/" + id + "#k" + secret[1:], format.ErrNoKey},
		{server + "/t/" + id + "#k" + secret + "a", format.ErrNoKey},
		{server + "/t/" + id + "#k" + secret[:51] + "1", format.ErrNoKey},
		{server + "/t/" + id + "#k" + secret[:51] + "b", format.ErrNoKey},
		{server + "/r/" + id + "#p" + secret, format.ErrNoKey},
	} {
		_, err := format.ParseLink(test.text)
		assert.Is(t, test.text, err, test.want)
		assert.Lacks(t, err.Error(), secret[2:20])
	}

	_, err := format.ParseLink(server + "/t/" + id + "#z" + secret)
	assert.True(t, "a newer one", err != nil && strings.Contains(err.Error(), "newer"))
}

// vector is what the program in the browser has to find too.
type vector struct {
	Secret   string `json:"link"`
	Password string `json:"typed"`
	Link     string `json:"known"`
	Access   string `json:"proof"`
	Identity string `json:"opens"`
}

func TestRoomsAreTheSameEverywhere(t *testing.T) {
	t.Parallel()

	var vectors []vector
	assert.OK(t, json.Unmarshal(assert.Must(os.ReadFile("testdata/rooms.json"))(t), &vectors))

	for _, one := range vectors {
		secret := assert.Must(format.ParseSecret(one.Secret))(t)
		room := assert.Must(secret.Room(one.Password))(t)
		assert.Equal(t, "room", vector{one.Secret, one.Password, room.Link, room.Access, room.Identity}, one)

		// The library writes the same text, so the check at its end is right.
		assert.Equal(t, "identity", assert.Must(room.Key())(t).String(), room.Identity)
	}

	composed, apart := assert.Must(fixed().Room("\u00e9"))(t), assert.Must(fixed().Room("e\u0301"))(t)
	assert.Equal(t, "one password in two forms", *composed, *apart)
	open := assert.Must(fixed().Room(""))(t)
	assert.True(t, "a password matters", open.Access != composed.Access)
	assert.Equal(t, "but not for the proof of the link", open.Link, composed.Link)
}

func TestLengthsTellLittle(t *testing.T) {
	t.Parallel()

	seen := map[int64]bool{}

	for size := int64(1); size < 1<<42; size += size/1000 + 1 {
		padded := format.Padded(size)
		seen[padded] = true

		if padded < size || size > 1<<16 && padded-size > size*12/100 || size >= 1<<30 && padded-size > size*4/100 {
			t.Fatalf("%d becomes %d", size, padded)
		}

		assert.Equal(t, "padded again", format.Padded(padded), padded)
	}

	assert.True(t, "few lengths", len(seen) < 1200)
	assert.Equal(t, "nothing", format.Padded(0), 1<<16)
}

func TestIndexesSurviveSealing(t *testing.T) {
	t.Parallel()

	identity := key(t)
	now := time.Date(2026, 3, 4, 5, 6, 7, 8, time.UTC)
	index := assert.Must(format.NewIndex([]format.File{{Path: "a/b \u00e9.txt", Size: 5, Modified: now}, {Path: "c"}}, now))(t)
	sealed := assert.Must(index.Seal(identity.Recipient()))(t)
	opened := assert.Must(format.OpenIndex(bytes.NewReader(sealed), identity))(t)

	assert.Equal(t, "index", *opened, *index)
	assert.Equal(t, "total", opened.Total(), int64(5))
	assert.OK(t, second(opened.Key()))

	many := make([]format.File, 300)
	for number := range many {
		many[number].Path = strings.Repeat("x", number+1)
	}

	larger := assert.Must(assert.Must(format.NewIndex(many[:200], now))(t).Seal(identity.Recipient()))(t)
	assert.Equal(t, "two hundred files look like two", len(larger), len(sealed))

	_, err := format.OpenIndex(bytes.NewReader(sealed), key(t))
	assert.Is(t, "another key", err, format.ErrDamage)
	_, err = format.OpenIndex(bytes.NewReader(sealed[:len(sealed)-1]), identity)
	assert.Is(t, "cut", err, format.ErrDamage)
}

func second[T any](_ T, err error) error { return err }

func TestListsThatDeceiveAreRefused(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"", ".", "..", "../x", "a/../../x", "/x", "a//b", "a/", "./a", `a\b`, "a\nb", "a\x1b[2J", "a\x00", "\xff", ".sendroom-x/y", ".SendRoom-", ".\u017fendroom-x", strings.Repeat("x", 1025), "a\u0085",
	} {
		_, err := format.NewIndex([]format.File{{Path: name}}, time.Now())
		assert.Is(t, name, err, format.ErrName)
	}

	for name, files := range map[string][]format.File{
		"none":     nil,
		"twice":    {{Path: "a"}, {Path: "a"}},
		"negative": {{Path: "a", Size: -1}},
		"overflow": {{Path: "a", Size: 1 << 61}, {Path: "b", Size: 1 << 61}},
		"many":     make([]format.File, format.MostFiles+1),
	} {
		_, err := format.NewIndex(files, time.Now())
		assert.True(t, name, err != nil)
	}

	long := make([]format.File, 5000)
	for number := range long {
		long[number].Path = strings.Repeat("x", 1000) + string(rune('a'+number%26)) + string(rune('a'+number/26%26)) + string(rune('a'+number/676))
	}

	_, err := assert.Must(format.NewIndex(long, time.Now()))(t).Seal(key(t).Recipient())
	assert.Is(t, "long names", err, format.ErrLong)
}

func TestWhatIsSealedByOthersIsChecked(t *testing.T) {
	t.Parallel()

	identity := key(t)

	for text, want := range map[string]error{
		"":                               format.ErrDamage,
		"[]":                             format.ErrDamage,
		`{"version":2}`:                  format.ErrNewer,
		`{"version":1,"files":[]}`:       format.ErrDamage,
		strings.Repeat(" ", 5<<20):       format.ErrBig,
		`{"version":1,"recipient":"x"}`:  format.ErrDamage,
		`{"version":1,"identity":"age"}`: format.ErrDamage,
	} {
		sealed := assert.Must(format.SealAll(identity.Recipient(), []byte(text)))(t)
		_, err := format.OpenIndex(bytes.NewReader(sealed), identity)
		assert.Is(t, text[:min(len(text), 40)], err, want)

		_, _, err = format.OpenCard(bytes.NewReader(sealed), identity)
		assert.True(t, "as a card", errors.Is(err, want) || errors.Is(err, format.ErrDamage))
	}
}

func TestCardsSurviveSealing(t *testing.T) {
	t.Parallel()

	identity, inbox := key(t), key(t)
	card := &format.Card{Version: format.Version, Recipient: inbox.Recipient().String(), Title: strings.Repeat("&", 200)}
	sealed := assert.Must(card.Seal(identity.Recipient()))(t)

	opened, recipient, err := format.OpenCard(bytes.NewReader(sealed), identity)
	assert.OK(t, err)
	assert.Equal(t, "card", *opened, *card)
	assert.Equal(t, "recipient", recipient.String(), card.Recipient)

	for _, title := range []string{"a\nb", strings.Repeat("x", 201), "\xff"} {
		_, err := (&format.Card{Title: title}).Seal(identity.Recipient())
		assert.Is(t, title, err, format.ErrTitle)
	}
}

func FuzzAnyLinkIsReadOrRefused(f *testing.F) {
	f.Add(server + "/t/" + id + "#k" + fixed().Text())
	f.Add(server + "/i/" + id + "#")
	f.Fuzz(func(t *testing.T, written string) {
		link, err := format.ParseLink(written)
		if err != nil {
			return
		}

		again, err := format.ParseLink(link.String())
		assert.OK(t, err)
		assert.Equal(t, "link", *again, *link)
	})
}
