package client //nolint:testpackage // it is a part of its own that nobody else needs

import (
	"testing"
	"time"

	"github.com/umpty/sendroom/internal/assert"
)

func TestAQuickConnectionSendsMoreAtATimeAndASlowOneLess(t *testing.T) {
	t.Parallel()

	const megabyte = 1 << 20

	at := newPace(4 * megabyte)

	for _, step := range []struct {
		took time.Duration
		want int
	}{
		{time.Millisecond, 2 * megabyte},
		{time.Millisecond, 4 * megabyte},
		{time.Millisecond, 4 * megabyte},
		{3 * time.Second, 4 * megabyte},
		{6 * time.Second, 2 * megabyte},
		{6 * time.Second, megabyte},
		{6 * time.Second, megabyte / 2},
		{6 * time.Second, megabyte / 2},
	} {
		at.sent(at.body, step.took)
		assert.Equal(t, "after "+step.took.String(), at.body, step.want)
	}

	at.sent(100, time.Millisecond)
	assert.Equal(t, "a small rest says nothing", at.body, megabyte/2)

	at = newPace(4 * megabyte)
	at.sent(at.body, time.Millisecond)
	assert.True(t, "there is something smaller", at.tooLarge())
	at.sent(at.body, time.Millisecond)
	assert.Equal(t, "never more again than a proxy took", at.body, megabyte)
	assert.True(t, "there is something smaller", at.tooLarge())
	assert.True(t, "there is nothing smaller", !at.tooLarge())
}
