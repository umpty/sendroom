package client

import "time"

const (
	firstBody    = 1 << 20
	smallestBody = 512 << 10
	shortTime    = 2 * time.Second
	longTime     = 5 * time.Second
)

// pace decides how much goes to the server in one request. A proxy in between can limit the size of a request, and how
// long it takes, so a slow connection sends less at a time.
type pace struct {
	body, most int
}

func newPace(most int) *pace { return &pace{firstBody, most} }

// sent notes that so many bytes arrived in one request.
func (p *pace) sent(size int, took time.Duration) {
	switch {
	case took > longTime:
		p.slower()
	case took < shortTime && size == p.body:
		p.body = min(2*p.body, p.most) //nolint:mnd // twice as much
	}
}

func (p *pace) slower() { p.body = max(p.body/2, min(smallestBody, p.most)) } //nolint:mnd // half of it

// tooLarge notes that something in between takes no request of this size. It tells whether to try a smaller one.
func (p *pace) tooLarge() bool {
	if p.body <= smallestBody {
		return false
	}

	p.slower()
	p.most = p.body

	return true
}
