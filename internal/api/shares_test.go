package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/vault"
)

func numbered(number int) string {
	digits := "x" + strings.Map(func(digit rune) rune { return digit - '0' + 'a' }, fmt.Sprintf("%03d", number))

	return digits + one[len(digits):]
}

// hold begins an upload and never ends it. It tells when the server answers, which it only does to refuse.
func (p *place) hold(t *testing.T, id string, refused chan<- string) {
	t.Helper()

	conn := assert.Must((&net.Dialer{}).DialContext(t.Context(), "tcp", p.Listener.Addr().String()))(t)
	t.Cleanup(func() { assert.OK(t, conn.Close()) })
	assert.Must(fmt.Fprintf(conn, "PATCH %s HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\nUpload-Offset: 0\r\nContent-Length: 10\r\n\r\nx", api.Prefix+transfers+id+"/upload", upload))(t)

	go func() {
		answer := make([]byte, len("HTTP/1.1 429"))
		if _, err := io.ReadFull(conn, answer); err == nil {
			refused <- string(answer)
		}
	}()
}

func TestWhoeverHasTheLinkOfARequestCannotTakeEveryUpload(t *testing.T) {
	t.Parallel()

	const each = 50

	room := newPlace(t)
	room.call(t, &ask{method: http.MethodPut, path: requests + other, proof: room.me, status: http.StatusCreated, body: asked(func(wanted map[string]any) {
		wanted["transfers"], wanted["bytes"] = each+1, 1000
	})})

	for number := range each + 1 {
		room.call(t, &ask{method: http.MethodPut, path: requests + other + "/transfers/" + numbered(number), proof: send, body: guest(), status: http.StatusCreated})
	}

	refused := make(chan string, each+1)
	for number := range each + 1 {
		room.hold(t, numbered(number), refused)
	}

	assert.Equal(t, "one is too many", <-refused, "HTTP/1.1 429")
	room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: announced(nil), status: http.StatusCreated})
	room.call(t, &ask{method: http.MethodPatch, path: transfers + one + "/upload", proof: upload, body: index + text, header: offset("0"), status: http.StatusOK})
}

func TestAPageGoesOnWhereTheLastOneEnded(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	owner := assert.Must(room.vault.Keys.Find(room.me))(t).ID

	for number := range 150 {
		assert.Must(room.vault.Create(&vault.Transfer{ID: numbered(number), Owner: owner, Size: 2, Index: 1, Keep: time.Hour}))(t)
	}

	var first, second api.Transfers

	path := strings.TrimSuffix(transfers, "/")
	assert.OK(t, json.Unmarshal([]byte(room.call(t, &ask{method: http.MethodGet, path: path, proof: room.me, status: http.StatusOK}).body), &first))
	assert.Equal(t, "the first page", len(first.Transfers), 100)

	// What the first page ended with is not there any more.
	assert.OK(t, room.vault.Remove(first.Transfers[99].ID))
	assert.OK(t, json.Unmarshal([]byte(room.call(t, &ask{method: http.MethodGet, path: path + "?after=" + first.Next, proof: room.me, status: http.StatusOK}).body), &second))
	assert.Equal(t, "the second page", len(second.Transfers), 50)
	assert.Equal(t, "it goes on", second.Transfers[0].ID, numbered(100))
	assert.Equal(t, "the end", second.Next, "")
}
