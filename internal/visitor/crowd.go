package visitor

import (
	"slices"
	"sync"
)

// Crowd limits how much one visitor has under way at once. For something new the oldest has to go.
type Crowd struct {
	most int

	mutex   sync.Mutex
	present map[string][]*member
}

type member struct {
	networks []Around
	leave    func()
}

// NewCrowd makes a crowd in which every visitor can be so many times.
func NewCrowd(most int) *Crowd { return &Crowd{most: most, present: map[string][]*member{}} }

// Enter counts something of a visitor until the result is called. When it has to go for something newer, it is told so
// and does not count any more.
func (c *Crowd) Enter(visitor *Visitor, sentAway func()) (leave func()) {
	own := &member{networks: visitor.networks(), leave: sentAway}

	c.mutex.Lock()
	defer c.mutex.Unlock()

	for _, one := range own.networks {
		if here := c.present[one.Network]; len(here) >= c.most*one.Visitors {
			oldest := here[0]
			c.remove(oldest)
			oldest.leave()
		}
	}

	for _, one := range own.networks {
		c.present[one.Network] = append(c.present[one.Network], own)
	}

	return func() {
		c.mutex.Lock()
		defer c.mutex.Unlock()

		c.remove(own)
	}
}

func (c *Crowd) remove(gone *member) {
	for _, one := range gone.networks {
		here := c.present[one.Network]
		if index := slices.Index(here, gone); index >= 0 {
			here = slices.Delete(here, index, index+1)
		}

		if c.present[one.Network] = here; len(here) == 0 {
			delete(c.present, one.Network)
		}
	}
}
