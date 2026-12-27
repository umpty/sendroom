package visible_test

import (
	"testing"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/visible"
)

func TestShowsWhatCannotBeSeen(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"plain <b>":              "plain <b>",
		"a\nb":                   `a\x0ab`,
		"a\x00\x1b[2Jb":          `a\x00\x1b[2Jb`,
		"\u202egnp.exe":          `\u{202e}gnp.exe`,
		"a\u200bb\ufeff":         `a\u{200b}b\u{feff}`,
		"\u3164\u2800":           `\u{3164}\u{2800}`,
		"a\u00a0b":               "a b",
		"\xff\ufffd":             `\xff` + "\ufffd",
		"\u0915\u094d\u200d":     "\u0915\u094d\u200d",
		"\U0001f468\u200d\u2695": "\U0001f468\u200d\u2695",
		"a\u200db":               `a\u{200d}b`,
	} {
		assert.Equal(t, "text", visible.Text(text, ""), want)
	}

	assert.Equal(t, "plain ones", visible.Text("a\n\tb\r", "\n\t"), "a\n\tb"+`\x0d`)
	assert.Equal(t, "marked", visible.Spans("a\x00b", ""), []visible.Span{{Text: "a"}, {Text: `\x00`, Marked: true}, {Text: "b"}})
}
