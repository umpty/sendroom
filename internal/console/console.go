// Package console is the only way out for text. What comes from others is shown in a way that cannot deceive.
package console

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/umpty/sendroom/internal/visible"
)

const (
	drawEvery  = 200 * time.Millisecond
	kilo       = 1000
	percent    = 100
	longLine   = 4096
	timeLayout = "2006-01-02 15:04"
)

var (
	errNoInput = errors.New("nothing came in")
	errRefused = errors.New("not done")
	// ErrNobody says that there is nobody to answer a question.
	ErrNobody = errors.New("nobody is there to ask, add --yes to do it without a question")
)

// Console is what a person or a script sees and types.
type Console struct {
	// Quiet leaves out what is no problem and was not asked for.
	Quiet bool
	// Advice is said after a problem.
	Advice string

	in       *bufio.Reader
	out, err io.Writer
	// typed tells whether a person types, and lively whether a line can be drawn again.
	typed, lively bool
	// hidden reads a line without showing it.
	hidden func() (string, error)

	drawn bool
	last  time.Time
	first time.Time
	from  int64
	doing string
}

// New takes the streams of the program.
func New() *Console {
	in := int(os.Stdin.Fd())

	return &Console{
		in: bufio.NewReaderSize(os.Stdin, longLine), out: os.Stdout, err: os.Stderr,
		typed: term.IsTerminal(in), lively: term.IsTerminal(int(os.Stderr.Fd())) && os.Getenv("TERM") != "dumb",
		hidden: func() (string, error) {
			text, err := term.ReadPassword(in)

			return string(text), err
		},
	}
}

// Fake is a console for tests, with somebody in front of it.
func Fake(typed string, out, err io.Writer) *Console {
	in := bufio.NewReader(strings.NewReader(typed))

	return &Console{in: in, out: out, err: err, typed: true, lively: true, hidden: func() (string, error) { return in.ReadString('\n') }}
}

// Result writes to the standard output. A failure matters, because this is what somebody asked for.
func (c *Console) Result(lines ...string) error {
	for _, line := range lines {
		if _, err := io.WriteString(c.out, visible.Text(line, "\t")+"\n"); err != nil {
			return fmt.Errorf("output: %w", err)
		}
	}

	return nil
}

// JSON writes one object as a line to the standard output.
func (c *Console) JSON(value any) error {
	text, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("output: %w", err)
	}

	if _, err := c.out.Write(append(text, '\n')); err != nil {
		return fmt.Errorf("output: %w", err)
	}

	return nil
}

// put writes to the standard error output.
func (c *Console) put(text string) {
	if _, err := io.WriteString(c.err, text); err != nil {
		// There is no other place to complain.
		return
	}
}

// Say writes a line to the standard error output.
func (c *Console) Say(line string) {
	c.Clear()

	c.put(visible.Text(line, "") + "\n")
}

// Note says something that --quiet leaves out.
func (c *Console) Note(line string) {
	if !c.Quiet {
		c.Say(line)
	}
}

// Problem says what went wrong, and what to do.
func (c *Console) Problem(err error) {
	for line := range strings.Lines(err.Error()) {
		c.Say("sendroom: " + strings.TrimSuffix(line, "\n"))
	}

	if c.Advice != "" {
		c.Say("sendroom: " + c.Advice)
	}
}

// Clear removes the line that shows how far something is.
func (c *Console) Clear() {
	if c.drawn {
		c.drawn = false

		c.put("\r\x1b[K")
	}
}

// Begin starts to show how far something is.
func (c *Console) Begin(doing string) func(done, all int64) {
	c.doing, c.first, c.last, c.from = doing, time.Time{}, time.Time{}, 0

	return c.progress
}

func (c *Console) progress(done, all int64) {
	now := time.Now()

	if c.first.IsZero() {
		c.first, c.from = now, done
	}

	if c.Quiet || !c.lively || now.Sub(c.last) < drawEvery {
		return
	}

	c.last, c.drawn = now, true

	line := fmt.Sprintf("%s %d%%  %s of %s", c.doing, done*percent/max(all, 1), Size(done), Size(all))

	if passed := now.Sub(c.first).Seconds(); passed > 1 && done > c.from {
		speed := float64(done-c.from) / passed
		line += fmt.Sprintf("  %s/s  %s left", Size(int64(speed)), time.Duration(float64(all-done)/speed*float64(time.Second)).Round(time.Second))
	}

	c.put("\r" + line + "\x1b[K")
}

// Retry says why nothing moves.
func (c *Console) Retry(err error, wait time.Duration) {
	if c.Quiet || !c.lively {
		return
	}

	c.drawn, c.last = true, time.Now()

	c.put("\r" + visible.Text(fmt.Sprintf("%s waits, trying again in %s: %v", c.doing, wait.Round(time.Second), err), "") + "\x1b[K")
}

// Line reads something from the environment, from a person or from a pipe.
func (c *Console) Line(variable, question string, hidden bool) (string, error) { //nolint:revive // whether it can be seen while it is typed
	if text := os.Getenv(variable); text != "" {
		return text, nil
	}

	if !c.typed {
		return c.read(variable)
	}

	c.Clear()

	c.put(question + ": ")

	if !hidden {
		return c.read(variable)
	}

	text, err := c.hidden()

	c.put("\n")

	if err != nil {
		return "", fmt.Errorf("input: %w", err)
	}

	return strings.TrimRight(text, "\r\n"), nil
}

// Asked tells whether a person typed the answer, and could have made a mistake.
func (c *Console) Asked(variable string) bool { return os.Getenv(variable) == "" && c.typed }

func (c *Console) read(variable string) (string, error) {
	text, err := c.in.ReadString('\n')
	if text = strings.TrimRight(text, "\r\n"); text != "" {
		return text, nil
	}

	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("input: %w", err)
	}

	return "", fmt.Errorf("%w: give it on the standard input or in %s", errNoInput, variable)
}

// Confirm asks a question that has to be answered with yes.
func (c *Console) Confirm(question string) error {
	if !c.typed {
		return ErrNobody
	}

	c.put(visible.Text(question, "") + " [y/N] ")

	if text, err := c.in.ReadString('\n'); err != nil || !strings.EqualFold(strings.TrimSpace(text), "y") {
		return errRefused
	}

	return nil
}

// Size writes a number of bytes for people.
func Size(bytes int64) string {
	units := []string{"B", "kB", "MB", "GB", "TB", "PB"}
	value, unit := float64(bytes), 0

	for value >= kilo-0.05 && unit < len(units)-1 {
		value /= kilo
		unit++
	}

	if unit == 0 {
		return strconv.FormatInt(bytes, 10) + " B"
	}

	return strconv.FormatFloat(value, 'f', 1, 64) + " " + units[unit]
}

// Count writes a number with its noun.
func Count(number int, one, many string) string {
	if number == 1 {
		return "1 " + one
	}

	return strconv.Itoa(number) + " " + many
}

// When writes a moment in the time of this machine.
func When(moment time.Time) string { return moment.Local().Format(timeLayout) }
