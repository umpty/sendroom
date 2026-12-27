package visitor

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"
)

// manyAccounts is how many networks a purse knows at once.
const manyAccounts = 20000

// Purse limits what visitors spend. Each can spend as much as any other, and those in one wider network have together
// what a few have.
type Purse struct {
	most   float64
	refill time.Duration

	mutex    sync.Mutex
	accounts map[string]account
}

// account is the part that a network spent of what it can, from 0 to 1, at a moment.
type account struct {
	spent float64
	at    time.Time
}

// NewPurse makes a purse. A visitor can spend the most at once, and as much again in the time that it takes to refill.
func NewPurse(most float64, refill time.Duration) *Purse {
	return &Purse{most: most, refill: refill, accounts: map[string]account{}}
}

// Take spends an amount, or nothing when the visitor or a network around him has not as much left.
func (p *Purse) Take(visitor *Visitor, amount float64, now time.Time) bool {
	return p.pay(visitor.networks(), amount, now)
}

// TakeAlone spends an amount of the visitor, whatever others in the networks around him did.
func (p *Purse) TakeAlone(visitor *Visitor, amount float64, now time.Time) bool {
	return p.pay(visitor.networks()[:1], amount, now)
}

func (p *Purse) pay(networks []Around, amount float64, now time.Time) bool {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	for _, one := range networks {
		// A little more, because the parts are not exact.
		const rounding = 1e-9

		if p.debt(one.Network, now)+p.part(one, amount) > 1+rounding {
			return false
		}
	}

	p.add(networks, amount, now)

	return true
}

// Give returns what was taken and not used after all.
func (p *Purse) Give(visitor *Visitor, amount float64, now time.Time) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	p.add(visitor.networks(), -amount, now)
}

// Spent tells which part of what he has a visitor spent, from 0 to 1.
func (p *Purse) Spent(visitor *Visitor, now time.Time) float64 {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.debt(visitor.Network, now)
}

func (p *Purse) part(network Around, amount float64) float64 {
	return amount / p.most / float64(network.Visitors)
}

func (p *Purse) debt(network string, now time.Time) float64 {
	one, found := p.accounts[network]
	if !found {
		return 0
	}

	return max(one.spent-float64(now.Sub(one.at))/float64(p.refill), 0)
}

func (p *Purse) add(networks []Around, amount float64, now time.Time) {
	for _, one := range networks {
		if _, known := p.accounts[one.Network]; !known && len(p.accounts) >= manyAccounts {
			p.forget(now)
		}

		p.accounts[one.Network] = account{spent: max(p.debt(one.Network, now)+p.part(one, amount), 0), at: now}
	}
}

// forget drops those who have everything again, and at least the half that spent the least.
func (p *Purse) forget(now time.Time) {
	networks := slices.SortedFunc(maps.Keys(p.accounts), func(one, other string) int {
		return cmp.Compare(p.debt(one, now), p.debt(other, now))
	})

	for index, network := range networks {
		if index < len(networks)/2 || p.debt(network, now) == 0 {
			delete(p.accounts, network)
		}
	}
}
