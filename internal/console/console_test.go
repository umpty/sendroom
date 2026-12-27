package console_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/console"
)

const variable = "SENDROOM_TEST_NOTHING"

var errSample = errors.New("first\nsecond \x1b[2J\u202e")

// full is a disk without room.
type full struct{}

func (full) Write([]byte) (int, error) { return 0, io.ErrShortWrite }

func TestNothingDeceivesTheReader(t *testing.T) {
	t.Parallel()

	var out, problems strings.Builder

	screen := console.Fake("", &out, &problems)
	assert.OK(t, screen.Result("1 B\ta\x1b[2J\u202eb\u200b"))
	assert.OK(t, screen.JSON("a\x1b"))
	assert.Equal(t, "output", out.String(), "1 B\ta\\x1b[2J\\u{202e}b\\u{200b}\n\"a\\u001b\"\n")

	screen.Advice = "again"
	screen.Note("one")
	screen.Quiet = true
	screen.Note("two")
	screen.Problem(errSample)
	assert.Equal(t, "problems", problems.String(), "one\nsendroom: first\nsendroom: second \\x1b[2J\\u{202e}\nsendroom: again\n")
}

func TestSaysWhenNothingCanBeWritten(t *testing.T) {
	t.Parallel()

	screen := console.Fake("", full{}, full{})
	screen.Say("nobody hears this")
	assert.Is(t, "a line", screen.Result("x"), io.ErrShortWrite)
	assert.Is(t, "an object", screen.JSON(1), io.ErrShortWrite)
	assert.True(t, "no object", screen.JSON(func() {}) != nil)
}

func TestShowsHowFarItIs(t *testing.T) {
	t.Parallel()

	var shown strings.Builder

	screen := console.Fake("", io.Discard, &shown)
	progress := screen.Begin("Sending")
	progress(0, 2000)
	progress(1, 2000)
	assert.Equal(t, "at first", shown.String(), "\rSending 0%  0 B of 2.0 kB\x1b[K")
	time.Sleep(1100 * time.Millisecond)
	progress(1000, 2000)
	assert.Contains(t, shown.String(), "Sending 50%  1.0 kB of 2.0 kB", "/s", " left")
	screen.Retry(errSample, time.Second)
	assert.Contains(t, shown.String(), "Sending waits, trying again in 1s: first\\x0asecond")
	shown.Reset()
	screen.Say("done")
	assert.Equal(t, "the line is cleared", shown.String(), "\r\x1b[Kdone\n")

	screen.Quiet = true
	shown.Reset()
	screen.Begin("Sending")(1, 2)
	screen.Retry(errSample, time.Second)
	assert.Equal(t, "quiet", shown.String(), "")
}

func TestReadsWhatIsTyped(t *testing.T) {
	t.Parallel()

	var shown strings.Builder

	screen := console.Fake("a link\r\nsecret\ny\nn\n\n", io.Discard, &shown)
	assert.Equal(t, "line", assert.Must(screen.Line(variable, "Link", false))(t), "a link")
	assert.Equal(t, "hidden", assert.Must(screen.Line(variable, "Key", true))(t), "secret")
	assert.True(t, "a person typed it", screen.Asked(variable))
	assert.OK(t, screen.Confirm("Delete it?"))
	assert.True(t, "no", screen.Confirm("Delete it?") != nil)
	assert.True(t, "nothing", screen.Confirm("Delete it?") != nil)
	assert.Equal(t, "questions", shown.String(), "Link: Key: \nDelete it? [y/N] Delete it? [y/N] Delete it? [y/N] ")

	_, err := screen.Line(variable, "Link", false)
	assert.Contains(t, err.Error(), variable)
	_, err = screen.Line(variable, "Key", true)
	assert.Is(t, "the end", err, io.EOF)
}

func TestWritesNumbersForPeople(t *testing.T) {
	t.Parallel()

	for bytes, want := range map[int64]string{0: "0 B", 999: "999 B", 1000: "1.0 kB", 999_949: "999.9 kB", 999_950: "1.0 MB", 5_300_000_000: "5.3 GB", 1 << 62: "4611.7 PB"} {
		assert.Equal(t, "size", console.Size(bytes), want)
	}

	assert.Equal(t, "one", console.Count(1, "file", "files"), "1 file")
	assert.Equal(t, "many", console.Count(0, "file", "files"), "0 files")
	assert.Equal(t, "time", len(console.When(time.Now())), len("2026-01-02 03:04"))
}
