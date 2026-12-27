package visitor_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/visitor"
)

const (
	stranger = "203.0.113.9"
	behind   = "198.51.100.1"
	proxy    = "127.0.0.1:1"
	local    = "127.0.0.1"
)

func around(networks ...string) []visitor.Around {
	counts := map[string]int{"/56": 2, "/48": 4}
	found := make([]visitor.Around, 0, len(networks))

	for _, network := range networks {
		found = append(found, visitor.Around{Network: network, Visitors: counts[network[len(network)-3:]]})
	}

	return found
}

func TestTellsWhoAsks(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		remote string
		header []string
		want   visitor.Visitor
	}{
		{"203.0.113.9:1", nil, visitor.Visitor{Address: stranger, Network: stranger}},
		{"203.0.113.9:1", []string{behind}, visitor.Visitor{Address: stranger, Network: stranger}},
		{proxy, []string{"6.6.6.6, 198.51.100.1"}, visitor.Visitor{Address: behind, Network: behind}},
		{"10.0.0.1:1", []string{"6.6.6.6", behind}, visitor.Visitor{Address: behind, Network: behind}},
		{"[::1]:1", []string{"2001:db8:1:2:3:4:5:6"}, visitor.Visitor{
			Address: "2001:db8:1:2:3:4:5:6", Network: "2001:db8:1:2::/64", Around: around("2001:db8:1::/56", "2001:db8:1::/48"),
		}},
		{"[::ffff:127.0.0.1]:1", []string{"::ffff:198.51.100.1"}, visitor.Visitor{Address: behind, Network: behind}},
		{proxy, nil, visitor.Visitor{Address: local, Network: local, Shared: true}},
		{proxy, []string{"nonsense"}, visitor.Visitor{Address: local, Network: local, Shared: true}},
		{"@", nil, visitor.Visitor{Address: "@", Network: "@", Shared: true}},
	} {
		request := &http.Request{RemoteAddr: test.remote, Header: http.Header{"X-Forwarded-For": test.header}}
		assert.Equal(t, test.remote, visitor.Of(request), test.want)
	}
}

func from(address string) *visitor.Visitor {
	found := visitor.Of(&http.Request{RemoteAddr: "[" + address + "]:1"})

	return &found
}

func TestAHouseholdHasOneNetwork(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "IPv4", from(stranger).Household(), stranger)
	assert.Equal(t, "IPv6", from("2001:db8:1:2ff::1").Household(), "2001:db8:1:200::/56")
}

func TestAPurseIsForOneVisitor(t *testing.T) {
	t.Parallel()

	now := time.Now()
	purse := visitor.NewPurse(3, time.Hour)
	one, other := from(stranger), from(behind)

	assert.True(t, "all at once", purse.Take(one, 2, now) && purse.Take(one, 1, now) && !purse.Take(one, 1, now))
	assert.True(t, "another one has his own", purse.Take(other, 3, now))
	assert.True(t, "a part comes back", !purse.Take(one, 1, now.Add(19*time.Minute)) && purse.Take(one, 1, now.Add(21*time.Minute)))
	assert.True(t, "and all of it", purse.Spent(one, now.Add(3*time.Hour)) == 0)

	purse.Give(other, 2, now)
	assert.True(t, "what was not used", purse.Take(other, 2, now) && !purse.Take(other, 1, now))
	assert.Equal(t, "spent", purse.Spent(other, now), 1.0)
}

func TestWiderNetworksShareAPurse(t *testing.T) {
	t.Parallel()

	now := time.Now()

	for _, test := range []struct {
		name    string
		address func(number int) string
		taken   int
	}{
		{"64 bits", func(number int) string { return fmt.Sprintf("2001:db8:1:1::%x", number) }, 10},
		{"56 bits", func(number int) string { return fmt.Sprintf("2001:db8:1:%x::1", number) }, 20},
		{"48 bits", func(number int) string { return fmt.Sprintf("2001:db8:1:%x::1", number*256) }, 40},
		{"IPv4", func(number int) string { return fmt.Sprintf("203.0.113.%d", number) }, 250},
	} {
		purse := visitor.NewPurse(10, time.Hour)
		taken := 0

		for number := range 250 {
			if purse.Take(from(test.address(number)), 1, now) {
				taken++
			}
		}

		assert.Equal(t, test.name, taken, test.taken)

		last := from(test.address(249))
		assert.Equal(t, test.name+", who has his own", purse.TakeAlone(last, 1, now), test.taken > 10)
	}
}

func TestAPurseForgetsThoseWhoSpentLittle(t *testing.T) {
	t.Parallel()

	now := time.Now()
	purse := visitor.NewPurse(10, time.Hour)
	greedy := from(stranger)
	assert.True(t, "all of it", purse.Take(greedy, 10, now))

	for number := range 60000 {
		purse.Take(from(fmt.Sprintf("10.%d.%d.%d", number>>16, number>>8&255, number&255)), 1, now)
	}

	assert.Equal(t, "still spent", purse.Spent(greedy, now), 1.0)
}

func TestTheOldestLeavesACrowd(t *testing.T) {
	t.Parallel()

	crowd := visitor.NewCrowd(3)
	gone := []int{}
	enter := func(number int, address string) func() {
		return crowd.Enter(from(address), func() { gone = append(gone, number) })
	}

	leave := enter(0, stranger)
	enter(1, stranger)
	enter(2, behind)
	leave()
	leave()
	enter(3, stranger)
	enter(4, stranger)
	assert.Equal(t, "there is room", gone, []int{})
	enter(5, stranger)
	enter(6, stranger)
	assert.Equal(t, "the oldest of the same visitor", gone, []int{1, 3})

	for number := range 8 {
		enter(10+number, fmt.Sprintf("2001:db8:1:%x::1", number))
	}

	assert.Equal(t, "a network of two visitors", gone, []int{1, 3, 10, 11})
}
