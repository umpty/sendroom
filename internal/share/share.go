// Package share divides places, so that nobody can take all of them.
package share

import "sync"

// Places are for what is under way at the same time.
type Places struct {
	all, each int

	mutex sync.Mutex
	taken int
	held  map[string]int
}

// New makes places, of which each owner can have a part.
func New(all, each int) *Places { return &Places{all: all, each: each, held: map[string]int{}} }

// Take gives a place to an owner until leave is called, or says that there is none.
func (p *Places) Take(owner string) (leave func(), found bool) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	if p.taken >= p.all || p.held[owner] >= p.each {
		return nil, false
	}

	p.taken++
	p.held[owner]++

	return sync.OnceFunc(func() { p.leave(owner) }), true
}

func (p *Places) leave(owner string) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	p.taken--
	p.held[owner]--

	if p.held[owner] == 0 {
		delete(p.held, owner)
	}
}
