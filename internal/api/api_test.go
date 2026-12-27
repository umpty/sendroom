package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/vault"
)

const (
	one    = "abcdefghijklmnopqrstuvwxya"
	other  = "bbcdefghijklmnopqrstuvwxya"
	inside = "cbcdefghijklmnopqrstuvwxya"
	absent = "dbcdefghijklmnopqrstuvwxya"
	access = "link.access"
	upload = "upload"
	send   = "send"
	inbox  = "inbox"
	index  = "index"
	text   = "0123456789"
)

// place is a server with what the document says about it.
type place struct {
	*httptest.Server

	vault     *vault.Vault
	data      string
	me, other string
	document  document
}

type schema struct {
	Reference  string            `json:"$ref"`
	Type       string            `json:"type"`
	Required   []string          `json:"required"`
	Properties map[string]schema `json:"properties"`
	Items      *schema           `json:"items"`
}

type media struct {
	Schema schema `json:"schema"`
}

type response struct {
	Reference string           `json:"$ref"`
	Content   map[string]media `json:"content"`
}

type operation struct {
	Responses map[string]response `json:"responses"`
}

type components struct {
	Schemas map[string]schema `json:"schemas"`
}

type document struct {
	Paths      map[string]map[string]operation `json:"paths"`
	Components components                      `json:"components"`
}

func newPlace(t *testing.T) *place {
	t.Helper()

	made := &place{data: t.TempDir()}
	log := slog.New(slog.DiscardHandler)
	made.vault = assert.Must(vault.Open(&vault.Options{Directory: made.data, Now: time.Now, Log: log}))(t)
	made.me = assert.Must(made.vault.Keys.Add("me"))(t)
	made.other = assert.Must(made.vault.Keys.Add("other"))(t)
	assert.OK(t, json.Unmarshal(assert.Must(os.ReadFile(filepath.Join("..", "..", "docs", "openapi.json")))(t), &made.document))
	made.Server = httptest.NewServer(api.New(&api.Options{Vault: made.vault, Longest: 24 * time.Hour, Now: time.Now, Log: log}))

	t.Cleanup(func() {
		made.Close()
		assert.OK(t, made.vault.Close())
	})

	return made
}

// ask is one question and what has to come back.
type ask struct {
	method, path, proof, body string

	header map[string]string
	status int
	kind   string
}

// answer is what came back.
type answer struct {
	status  int
	header  http.Header
	cookies []*http.Cookie
	body    string
}

// call asks, and holds the answer against the document.
func (p *place) call(t *testing.T, one *ask) *answer {
	t.Helper()

	got := p.do(t, one)
	if got.status != one.status {
		t.Fatalf("%s %s: %d %s, want %d", one.method, one.path, got.status, got.body, one.status)
	}

	if one.kind != "" {
		assert.Contains(t, got.body, `"`+one.kind+`"`)
	}

	p.documented(t, one, got)

	return got
}

func (p *place) do(t *testing.T, one *ask) *answer {
	t.Helper()

	request := assert.Must(http.NewRequestWithContext(t.Context(), one.method, p.URL+api.Prefix+one.path, strings.NewReader(one.body)))(t)
	if one.proof != "" {
		request.Header.Set("Authorization", "Bearer "+one.proof)
	}

	for name, value := range one.header {
		request.Header.Set(name, value)
	}

	return do(t, request)
}

func do(t *testing.T, request *http.Request) *answer {
	t.Helper()

	response, err := http.DefaultClient.Do(request)
	assert.OK(t, err)

	body := assert.Must(io.ReadAll(response.Body))(t)
	assert.OK(t, response.Body.Close())

	return &answer{response.StatusCode, response.Header, response.Cookies(), string(body)}
}

func (p *place) documented(t *testing.T, one *ask, got *answer) {
	t.Helper()

	path, _, _ := strings.Cut(one.path, "?")

	for pattern, operations := range p.document.Paths {
		if !fits(path, strings.TrimPrefix(pattern, "/")) {
			continue
		}

		described, found := operations[strings.ToLower(one.method)].Responses[strconv.Itoa(got.status)]
		if !found {
			t.Errorf("%s %s: %d is not in the document", one.method, pattern, got.status)

			return
		}

		kind, _, _ := strings.Cut(got.header.Get("Content-Type"), ";")
		if described.Reference != "" {
			assert.Equal(t, "type of a problem", kind, "application/problem+json")
			p.shaped(t, &schema{Reference: "#/components/schemas/Problem"}, got.body)

			return
		}

		if len(described.Content) == 0 {
			assert.Equal(t, "body", got.body, "")

			return
		}

		shape, found := described.Content[kind]
		assert.True(t, kind+" is in the document", found)

		if kind == "application/json" {
			p.shaped(t, &shape.Schema, got.body)
		}

		return
	}

	t.Errorf("%s is not in the document", path)
}

func fits(path, pattern string) bool {
	parts, wanted := strings.Split(path, "/"), strings.Split(pattern, "/")

	return slices.EqualFunc(parts, wanted, func(part, want string) bool { return part == want || strings.HasPrefix(want, "{") })
}

func (p *place) shaped(t *testing.T, want *schema, content string) {
	t.Helper()

	var value any
	assert.OK(t, json.Unmarshal([]byte(content), &value))
	p.compare(t, want, value)
}

func (p *place) compare(t *testing.T, want *schema, value any) {
	t.Helper()

	if want.Reference != "" {
		found, exists := p.document.Components.Schemas[strings.TrimPrefix(want.Reference, "#/components/schemas/")]
		assert.True(t, want.Reference+" exists", exists)
		p.compare(t, &found, value)

		return
	}

	switch value := value.(type) {
	case map[string]any:
		for _, name := range want.Required {
			_, found := value[name]
			assert.True(t, name+" is there", found)
		}

		for name, inner := range value {
			property, found := want.Properties[name]
			assert.True(t, name+" is in the document", found)
			p.compare(t, &property, inner)
		}
	case []any:
		assert.Equal(t, "type", want.Type, "array")

		for _, inner := range value {
			p.compare(t, want.Items, inner)
		}
	case string:
		assert.Equal(t, "type", want.Type, "string")
	case float64:
		assert.Equal(t, "type", want.Type, "integer")
	default:
		t.Errorf("%T is not expected", value)
	}
}

func announced(change func(map[string]any)) string {
	wanted := map[string]any{
		"size": len(index + text), "index_size": len(index), "upload_hash": vault.Hash(upload), "link_hash": vault.Hash("link"), "access_hash": vault.Hash("access"), "keep": 3600, "downloads": 1,
	}

	if change != nil {
		change(wanted)
	}

	return marshal(wanted)
}

func asked(change func(map[string]any)) string {
	wanted := map[string]any{"send_hash": vault.Hash(send), "inbox_hash": vault.Hash(inbox), "card": "Y2FyZA==", "keep": 3600, "bytes": 100, "transfers": 2}

	if change != nil {
		change(wanted)
	}

	return marshal(wanted)
}

func marshal(value any) string {
	content, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}

	return string(content)
}

func offset(value string) map[string]string { return map[string]string{"Upload-Offset": value} }

const (
	transfers = "transfers/"
	requests  = "requests/"
	session   = "session"
	ticketed  = "ticket"
	mine      = "my key"
	another   = "another key"
)

func ticket() string { return transfers + one + "/downloads/" + vault.Hash(ticketed) }

// fill makes a transfer that is complete, and a request with one in it.
func (p *place) fill(t *testing.T) {
	t.Helper()
	p.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: p.me, body: announced(nil), status: http.StatusCreated})
	p.call(t, &ask{method: http.MethodPatch, path: transfers + one + "/upload", proof: upload, body: index + text, header: offset("0"), status: http.StatusOK})
	p.call(t, &ask{method: http.MethodPut, path: requests + other, proof: p.me, body: asked(nil), status: http.StatusCreated})
	p.call(t, &ask{method: http.MethodPut, path: requests + other + "/transfers/" + inside, proof: send, body: guest(), status: http.StatusCreated})
	p.call(t, &ask{method: http.MethodPatch, path: transfers + inside + "/upload", proof: upload, body: index + text, header: offset("0"), status: http.StatusOK})
}

func guest() string {
	return announced(func(wanted map[string]any) {
		delete(wanted, "link_hash")
		delete(wanted, "access_hash")
		delete(wanted, "keep")
		delete(wanted, "downloads")
	})
}

func TestEveryRouteAsksWhoItIs(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	room.fill(t)

	proofs := map[string]string{
		"nobody": "", "somebody": "x", another: room.other, mine: room.me, access: access, upload: upload, send: send, inbox: inbox, ticketed: ticketed,
	}

	for _, test := range []struct {
		method, path, body string
		allowed            []string
	}{
		{http.MethodGet, session, "", []string{mine, another}},
		{http.MethodGet, strings.TrimSuffix(transfers, "/"), "", []string{mine, another}},
		{http.MethodPut, transfers + absent, "{", []string{mine, another}},
		{http.MethodGet, transfers + one, "", []string{access}},
		{http.MethodGet, transfers + inside, "", []string{inbox}},
		{http.MethodGet, transfers + one + "/upload", "", []string{upload}},
		{http.MethodPatch, transfers + one + "/upload", "x", []string{upload}},
		{http.MethodGet, transfers + one + "/index", "", []string{access}},
		{http.MethodGet, transfers + inside + "/index", "", []string{inbox}},
		{http.MethodPut, ticket(), "", []string{access}},
		{http.MethodGet, transfers + one + "/content", "", []string{ticketed}},
		{http.MethodGet, "requests", "", []string{mine, another}},
		{http.MethodPut, requests + absent, "{", []string{mine, another}},
		{http.MethodGet, requests + other + "/invitation", "", []string{send}},
		{http.MethodGet, requests + other + "/transfers", "", []string{inbox}},
		{http.MethodPut, requests + other + "/transfers/" + absent, "{", []string{send}},
	} {
		for who, proof := range proofs {
			// Every one is another visitor, because wrong tries are counted.
			request := assert.Must(http.NewRequestWithContext(t.Context(), test.method, room.URL+api.Prefix+test.path, strings.NewReader(test.body)))(t)
			request.Header.Set("Authorization", "Bearer "+proof)
			request.Header.Set("X-Forwarded-For", "2001:db8:"+strconv.FormatInt(int64(len(who+test.path)), 16)+":"+strconv.FormatInt(int64(len(test.method)), 16)+"::1")

			status := do(t, request).status

			refused := status == http.StatusUnauthorized || status == http.StatusForbidden
			if refused == slices.Contains(test.allowed, who) || status == http.StatusTooManyRequests {
				t.Errorf("%s %s by %s: %d", test.method, test.path, who, status)
			}
		}
	}
}

func TestOnlyTheOwnerDeletes(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	room.fill(t)

	room.call(t, &ask{method: http.MethodDelete, path: transfers + one, proof: room.other, status: http.StatusNotFound})
	room.call(t, &ask{method: http.MethodDelete, path: transfers + absent, status: http.StatusNotFound})

	for _, proof := range []string{"", "x", access, send, inbox, ticketed} {
		room.call(t, &ask{method: http.MethodDelete, path: transfers + one, proof: proof, status: http.StatusForbidden})
	}

	for _, proof := range []string{"", "x", access, send, inbox} {
		room.call(t, &ask{method: http.MethodDelete, path: requests + other, proof: proof, status: http.StatusUnauthorized})
	}

	room.call(t, &ask{method: http.MethodDelete, path: requests + other, proof: room.other, status: http.StatusNotFound})
	room.call(t, &ask{method: http.MethodDelete, path: transfers + inside, proof: send, status: http.StatusForbidden})
	room.call(t, &ask{method: http.MethodDelete, path: transfers + inside, proof: inbox, status: http.StatusNoContent})
	room.call(t, &ask{method: http.MethodDelete, path: transfers + one, proof: room.me, status: http.StatusNoContent})
	room.call(t, &ask{method: http.MethodDelete, path: requests + other, proof: room.me, status: http.StatusNoContent})
	room.call(t, &ask{method: http.MethodDelete, path: requests + other, proof: room.me, status: http.StatusNotFound})

	room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: announced(nil), status: http.StatusCreated})
	room.call(t, &ask{method: http.MethodDelete, path: transfers + one, proof: upload, status: http.StatusNoContent})
	assert.Equal(t, "files", len(assert.Must(os.ReadDir(filepath.Join(room.data, "transfers")))(t)), 0)
}

func TestSendsAndReceives(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	room.fill(t)

	got := room.call(t, &ask{method: http.MethodGet, path: transfers + one + "/index", proof: access, status: http.StatusOK})
	assert.Equal(t, "list", got.body, index)
	room.call(t, &ask{method: http.MethodGet, path: transfers + one + "/content", proof: access, status: http.StatusForbidden})
	room.call(t, &ask{method: http.MethodPut, path: ticket(), proof: access, status: http.StatusOK})
	room.call(t, &ask{method: http.MethodPut, path: ticket(), proof: access, status: http.StatusOK})
	room.call(t, &ask{method: http.MethodPut, path: strings.Replace(ticket(), vault.Hash(ticketed), vault.Hash("x"), 1), proof: access, status: http.StatusGone, kind: api.TypeUsed})
	room.call(t, &ask{method: http.MethodPut, path: transfers + one + "/downloads/x", proof: access, status: http.StatusBadRequest})

	got = room.call(t, &ask{method: http.MethodGet, path: transfers + one + "/content", proof: ticketed, status: http.StatusOK})
	assert.Equal(t, "content", got.body, text)

	got = room.call(t, &ask{method: http.MethodGet, path: transfers + one + "/content", proof: ticketed, header: map[string]string{"Range": "bytes=3-5"}, status: http.StatusPartialContent})
	assert.Equal(t, "part", got.body, "345")
	assert.Equal(t, "place", got.header.Get("Content-Range"), "bytes 3-5/10")
	room.call(t, &ask{method: http.MethodGet, path: transfers + one + "/content", proof: ticketed, header: map[string]string{"Range": "bytes=10-"}, status: http.StatusRequestedRangeNotSatisfiable})
	assert.Equal(t, "nobody keeps it", got.header.Get("Cache-Control"), "no-store")

	for _, proof := range []string{"", "x", access} {
		room.call(t, &ask{method: http.MethodDelete, path: ticket(), proof: proof, status: http.StatusForbidden})
	}

	room.call(t, &ask{method: http.MethodDelete, path: ticket(), proof: ticketed, status: http.StatusNoContent})
	room.call(t, &ask{method: http.MethodGet, path: transfers + one, proof: access, status: http.StatusNotFound, kind: api.TypeGone})

	got = room.call(t, &ask{method: http.MethodGet, path: strings.TrimSuffix(transfers, "/"), proof: room.me, status: http.StatusOK})
	assert.Contains(t, got.body, inside)
	got = room.call(t, &ask{method: http.MethodGet, path: strings.TrimSuffix(transfers, "/"), proof: room.other, status: http.StatusOK})
	assert.Equal(t, "nothing of others", got.body, `{"transfers":[]}`+"\n")
	got = room.call(t, &ask{method: http.MethodGet, path: "requests", proof: room.me, status: http.StatusOK})
	assert.Contains(t, got.body, other)
	got = room.call(t, &ask{method: http.MethodGet, path: requests + other + "/transfers", proof: inbox, status: http.StatusOK})
	assert.Contains(t, got.body, inside)
	got = room.call(t, &ask{method: http.MethodGet, path: requests + other + "/invitation", proof: send, status: http.StatusOK})
	assert.Contains(t, got.body, `"bytes":85`, `"transfers":1`)
	room.call(t, &ask{method: http.MethodGet, path: session, proof: room.me, status: http.StatusOK})
}

func TestWrongMessagesAreRefused(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	set := func(name string, value any) func(map[string]any) {
		return func(wanted map[string]any) { wanted[name] = value }
	}

	for _, body := range []string{
		"", "{", "[]", `"x"`, announced(nil) + "x", announced(set("unknown", 1)), announced(set("size", 5)), announced(set("size", -1)), announced(set("size", "x")),
		announced(set("index_size", 0)), announced(set("index_size", 1<<30)), announced(set("keep", 59)), announced(set("keep", 86401)), announced(set("keep", int64(1)<<62)),
		announced(set("downloads", -1)), announced(set("downloads", 1001)), announced(set("access_hash", "x")), announced(set("link_hash", "x")), announced(set("link_hash", vault.Hash("access"))), announced(set("upload_hash", strings.Repeat("A", 64))),
	} {
		room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: body, status: http.StatusBadRequest, kind: api.TypeInvalid})
	}

	room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: announced(set("size", int64(1)<<51)), status: http.StatusRequestEntityTooLarge})
	room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: announced(set("size", int64(1)<<50)), status: http.StatusInsufficientStorage, kind: api.TypeFull})
	room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: strings.Repeat(" ", 70<<10), status: http.StatusRequestEntityTooLarge})

	for _, body := range []string{
		"{", asked(set("send_hash", "x")), asked(set("inbox_hash", vault.Hash(send))), asked(set("card", "")), asked(set("card", strings.Repeat("x", 20<<10))), asked(set("card", "?")),
		asked(set("bytes", 0)), asked(set("transfers", 0)), asked(set("transfers", 1001)), asked(set("keep", 0)),
	} {
		room.call(t, &ask{method: http.MethodPut, path: requests + one, proof: room.me, body: body, status: http.StatusBadRequest, kind: api.TypeInvalid})
	}

	for _, id := range []string{"x", strings.ToUpper(one), "..%2f..%2fkeys", one[:25] + "1", one[:25] + "b"} {
		room.call(t, &ask{method: http.MethodPut, path: transfers + id, proof: room.me, body: announced(nil), status: http.StatusNotFound})
		room.call(t, &ask{method: http.MethodPut, path: requests + id, proof: room.me, body: asked(nil), status: http.StatusNotFound})
	}

	room.fill(t)
	room.call(t, &ask{method: http.MethodPut, path: requests + other + "/transfers/" + absent, proof: send, body: announced(nil), status: http.StatusBadRequest})
	room.call(t, &ask{method: http.MethodPut, path: requests + other, proof: room.me, body: asked(set("send_hash", vault.Hash("x"))), status: http.StatusConflict})
	room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: announced(set("size", 20)), status: http.StatusConflict, kind: api.TypeTaken})
}

func TestUploadsSayWhereTheyAre(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	room.call(t, &ask{method: http.MethodPut, path: transfers + one, proof: room.me, body: announced(nil), status: http.StatusCreated})
	path := transfers + one + "/upload"

	for _, header := range []string{"", "x", "-1", "99999999999999999999"} {
		room.call(t, &ask{method: http.MethodPatch, path: path, proof: upload, body: "x", header: offset(header), status: http.StatusBadRequest})
	}

	room.call(t, &ask{method: http.MethodPatch, path: path, proof: upload, body: "ind", header: offset("0"), status: http.StatusOK})
	got := room.call(t, &ask{method: http.MethodPatch, path: path, proof: upload, body: "ind", header: offset("0"), status: http.StatusConflict, kind: api.TypeOffset})
	assert.Contains(t, got.body, `"received":3`)
	room.call(t, &ask{method: http.MethodPatch, path: path, proof: upload, body: strings.Repeat("x", 13), header: offset("3"), status: http.StatusRequestEntityTooLarge})
	room.call(t, &ask{method: http.MethodGet, path: transfers + one, proof: access, status: http.StatusConflict, kind: api.TypePartial})
	room.call(t, &ask{method: http.MethodGet, path: path, proof: upload, status: http.StatusOK})

	// Without a length nobody knows whether it fits.
	conn := assert.Must((&net.Dialer{}).DialContext(t.Context(), "tcp", room.Listener.Addr().String()))(t)
	assert.Must(fmt.Fprintf(conn, "PATCH %s HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\nUpload-Offset: 3\r\nTransfer-Encoding: chunked\r\n\r\n1\r\nx\r\n", api.Prefix+path, upload))(t)

	answer := make([]byte, len("HTTP/1.1 411"))
	assert.Must(io.ReadFull(conn, answer))(t)
	assert.Equal(t, "answer", string(answer), "HTTP/1.1 411")
	assert.OK(t, conn.Close())
}

func browser(origin string) map[string]string {
	return map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}
}

func TestSigningIn(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	body := signature(room.me)
	signIn := func(header map[string]string, status int) []*http.Cookie {
		return room.call(t, &ask{method: http.MethodPost, path: session, body: body, header: header, status: status}).cookies
	}

	cookies := signIn(browser(room.URL), http.StatusOK)
	assert.True(t, "a careful cookie", len(cookies) == 1 && cookies[0].HttpOnly && cookies[0].SameSite == http.SameSiteStrictMode && cookies[0].Name == "sendroom")

	secure := signIn(browser(strings.Replace(room.URL, "http:", "https:", 1)), http.StatusOK)[0]
	assert.True(t, "a secure cookie", secure.Secure && secure.Name == "__Host-sendroom" && secure.Path == "/" && secure.Domain == "")

	signIn(browser("https://evil.example"), http.StatusForbidden)
	signIn(map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden)
	signIn(map[string]string{"Origin": "null"}, http.StatusForbidden)

	room.call(t, &ask{method: http.MethodPost, path: session, body: `{"key":"x"}`, status: http.StatusForbidden, kind: api.TypeDenied})
	room.call(t, &ask{method: http.MethodPost, path: session, body: `{"key":""}`, status: http.StatusForbidden, kind: api.TypeDenied})
	room.call(t, &ask{method: http.MethodPost, path: session, body: strings.Repeat("x", 70<<10), status: http.StatusRequestEntityTooLarge})

	signed := func(more map[string]string) map[string]string {
		header := map[string]string{"Cookie": cookies[0].Name + "=" + cookies[0].Value}
		maps.Copy(header, more)

		return header
	}

	room.call(t, &ask{method: http.MethodGet, path: session, header: signed(nil), status: http.StatusOK})
	room.call(t, &ask{method: http.MethodPut, path: transfers + one, header: signed(browser(room.URL)), body: announced(nil), status: http.StatusCreated})
	room.call(t, &ask{method: http.MethodPut, path: transfers + absent, header: signed(browser("https://evil.example")), body: announced(nil), status: http.StatusForbidden, kind: api.TypeForeign})
	room.call(t, &ask{method: http.MethodDelete, path: session, header: signed(browser("https://evil.example")), status: http.StatusForbidden})
	room.call(t, &ask{method: http.MethodDelete, path: session, header: signed(browser(room.URL)), status: http.StatusNoContent})
	room.call(t, &ask{method: http.MethodGet, path: session, header: signed(nil), status: http.StatusUnauthorized, kind: api.TypeSignIn})

	// The session ends with its key.
	cookies = signIn(browser(room.URL), http.StatusOK)
	assert.OK(t, room.vault.Keys.Remove("me"))
	room.call(t, &ask{method: http.MethodGet, path: session, header: signed(nil), status: http.StatusUnauthorized})
}

func TestSigningInNeedsHTTPS(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	request := assert.Must(http.NewRequestWithContext(t.Context(), http.MethodPost, room.URL+api.Prefix+session, strings.NewReader(signature(room.me))))(t)
	request.Host = "send.example.org"
	request.Header.Set("Origin", "http://send.example.org")

	got := do(t, request)
	assert.Contains(t, got.body, api.TypeInsecure)
	assert.Equal(t, "cookies", len(got.cookies), 0)

	// Another site of the same domain could set the cookie that has no prefix.
	cookies := room.call(t, &ask{method: http.MethodPost, path: session, body: signature(room.me), header: browser(room.URL), status: http.StatusOK}).cookies
	for host, status := range map[string]int{"localhost": http.StatusOK, "send.example.org": http.StatusUnauthorized} {
		request = assert.Must(http.NewRequestWithContext(t.Context(), http.MethodGet, room.URL+api.Prefix+session, http.NoBody))(t)
		request.Host = host
		request.AddCookie(cookies[0])
		assert.Equal(t, host, do(t, request).status, status)
	}
}

func TestWrongPasswordsRunOut(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	room.fill(t)

	try := func(from, proof string, status int, kind string) {
		t.Helper()
		room.call(t, &ask{method: http.MethodGet, path: transfers + one, proof: proof, header: map[string]string{"X-Forwarded-For": from}, status: status, kind: kind})
	}

	// Whoever knows only the name of a transfer takes nothing from those who have its link.
	for number := range 300 {
		for _, proof := range []string{"", "x", "x.access"} {
			try("192.0.2.1", proof, http.StatusForbidden, api.TypeDenied)
			try("198.51.100."+strconv.Itoa(number%200), proof, http.StatusForbidden, api.TypeDenied)
		}
	}

	try("192.0.2.1", access, http.StatusOK, "")
	room.call(t, &ask{method: http.MethodPut, path: ticket(), proof: access, status: http.StatusOK})

	const wrong = "link.x"
	for range 10 {
		try("192.0.2.1", wrong, http.StatusForbidden, api.TypeTyped)
	}

	try("192.0.2.1", wrong, http.StatusTooManyRequests, api.TypeGuesses)
	try("192.0.2.1", access, http.StatusTooManyRequests, api.TypeGuesses)
	try("192.0.2.1", "x", http.StatusForbidden, api.TypeDenied)
	try("192.0.2.2", access, http.StatusOK, "")

	for number := range 90 {
		try("198.51.100."+strconv.Itoa(number), wrong, http.StatusForbidden, api.TypeTyped)
	}

	try("192.0.2.3", access, http.StatusTooManyRequests, api.TypeGuesses)
	try("192.0.2.3", access+".x", http.StatusTooManyRequests, api.TypeGuesses)
	room.call(t, &ask{method: http.MethodGet, path: transfers + inside, proof: inbox, header: map[string]string{"X-Forwarded-For": "192.0.2.3"}, status: http.StatusOK})

	// A download that began goes on, whatever others do.
	try("192.0.2.3", access+"."+ticketed, http.StatusOK, "")
	try("192.0.2.3", wrong+"."+ticketed, http.StatusForbidden, api.TypeTyped)

	for _, path := range []string{transfers + one + "/index", transfers + one + "/content"} {
		proof := access + "." + ticketed
		if strings.HasSuffix(path, "content") {
			proof = ticketed
		}

		room.call(t, &ask{method: http.MethodGet, path: path, proof: proof, status: http.StatusOK})
	}

	room.call(t, &ask{method: http.MethodPut, path: ticket(), proof: access + "." + ticketed, status: http.StatusOK})
}

func TestARequestEndsWithItsKey(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	room.fill(t)
	assert.OK(t, room.vault.Keys.Remove("me"))
	room.call(t, &ask{method: http.MethodGet, path: requests + other + "/invitation", proof: send, status: http.StatusGone, kind: api.TypeClosed})
	room.call(t, &ask{method: http.MethodPut, path: requests + other + "/transfers/" + absent, proof: send, body: guest(), status: http.StatusGone, kind: api.TypeClosed})
	room.call(t, &ask{method: http.MethodGet, path: transfers + inside, proof: inbox, status: http.StatusOK})
	room.call(t, &ask{method: http.MethodGet, path: transfers + one, proof: access, status: http.StatusOK})
}

func TestEveryRouteIsInTheDocument(t *testing.T) {
	t.Parallel()

	described := []string{}

	for path, operations := range newPlace(t).document.Paths {
		for method := range operations {
			described = append(described, strings.ToUpper(method)+" "+strings.TrimPrefix(path, "/"))
		}
	}

	slices.Sort(described)
	assert.Equal(t, "routes", api.Routes(), described)
}

// Whatever the disk does, the answer is no success and says nothing about the server.
func TestADiskThatFails(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	room.fill(t)

	ruin := func(parts ...string) {
		path := filepath.Join(append([]string{room.data}, parts...)...)
		assert.OK(t, os.RemoveAll(path))
		assert.OK(t, os.MkdirAll(filepath.Join(path, "x"), 0o700))
	}
	fails := func(one *ask) {
		t.Helper()

		got := room.do(t, one)
		assert.Equal(t, one.method+" "+one.path, got.status, http.StatusInternalServerError)
		assert.Contains(t, got.body, api.TypeUnhandled)
		assert.Lacks(t, got.body, room.data)
	}

	ruin("transfers", one, "state.json")
	fails(&ask{method: http.MethodPut, path: ticket(), proof: access})
	fails(&ask{method: http.MethodDelete, path: transfers + one, proof: room.me})

	room.call(t, &ask{method: http.MethodPut, path: transfers + absent, proof: room.me, body: announced(nil), status: http.StatusCreated})
	ruin("transfers", absent, "content")
	fails(&ask{method: http.MethodPatch, path: transfers + absent + "/upload", proof: upload, body: "x", header: offset("0")})

	assert.OK(t, os.RemoveAll(filepath.Join(room.data, "transfers")))
	fails(&ask{method: http.MethodPut, path: transfers + "ebcdefghijklmnopqrstuvwxya", proof: room.me, body: announced(nil)})
	assert.OK(t, os.RemoveAll(filepath.Join(room.data, "requests")))
	fails(&ask{method: http.MethodPut, path: requests + absent, proof: room.me, body: asked(nil)})
	fails(&ask{method: http.MethodDelete, path: requests + other, proof: room.me})

	ruin("sessions.json")
	room.call(t, &ask{method: http.MethodPost, path: session, body: signature(room.me), status: http.StatusOK})
	ruin("keys.json")
	fails(&ask{method: http.MethodGet, path: session, proof: room.me})
}

func signature(key string) string { return marshal(map[string]string{"key": key}) }
