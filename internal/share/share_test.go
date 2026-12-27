package share_test

import (
	"testing"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/share"
)

func TestNobodyTakesAllPlaces(t *testing.T) {
	t.Parallel()

	places := share.New(3, 2)
	take := func(owner string) func() {
		leave, _ := places.Take(owner)

		return leave
	}

	first := take("a")
	assert.True(t, "a second one", take("a") != nil)
	assert.True(t, "no third one", take("a") == nil)
	assert.True(t, "one of another", take("b") != nil)
	assert.True(t, "all are taken", take("c") == nil)

	first()
	first()
	assert.True(t, "one is free", take("c") != nil)
	assert.True(t, "and only one", take("d") == nil)
}
