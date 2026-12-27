// Package visible shows text from strangers in a way that nobody is deceived by letters that cannot be seen.
package visible

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Span is a piece of text. A marked one stands for something that cannot be seen or that deceives the eye.
type Span struct {
	Text   string
	Marked bool
}

// Spans makes every character of a text visible, apart from those that are plain by request.
func Spans(text, plain string) []Span {
	var (
		spans []Span
		run   strings.Builder
	)

	mark := func(format string, value any) {
		if run.Len() > 0 {
			spans = append(spans, Span{Text: run.String()})
			run.Reset()
		}

		spans = append(spans, Span{fmt.Sprintf(format, value), true})
	}

	for index, letter := range text {
		switch {
		case letter == utf8.RuneError && !strings.HasPrefix(text[index:], string(utf8.RuneError)):
			mark(`\x%02x`, text[index])
		case strings.ContainsRune(plain, letter), harmless(text, index, letter):
			run.WriteRune(letter)
		case letter < utf8.RuneSelf:
			mark(`\x%02x`, letter)
		case unicode.Is(unicode.Zs, letter):
			run.WriteByte(' ')
		default:
			mark(`\u{%x}`, letter)
		}
	}

	if run.Len() > 0 {
		spans = append(spans, Span{Text: run.String()})
	}

	return spans
}

func harmless(text string, index int, letter rune) bool {
	return unicode.IsPrint(letter) && !blank(letter) || joins(text, index, letter)
}

// blank finds letters that print as nothing.
func blank(letter rune) bool {
	switch letter {
	case '\u115f', '\u1160', '\u3164', '\uffa0', '\u2800', '\u034f', '\u17b4', '\u17b5':
		return true
	default:
		return false
	}
}

// joins finds the two joiners where they belong: between letters of scripts that need them, and inside of pictograms.
func joins(text string, index int, letter rune) bool {
	if letter != '\u200c' && letter != '\u200d' {
		return false
	}

	before, _ := utf8.DecodeLastRuneInString(text[:index])

	return before > '\u02ff' && before != '\u200c' && before != '\u200d' && !unicode.Is(unicode.Cf, before)
}

// Text is a text in one piece.
func Text(text, plain string) string {
	var joined strings.Builder
	for _, span := range Spans(text, plain) {
		joined.WriteString(span.Text)
	}

	return joined.String()
}
