package site_test

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/site"
)

const (
	id   = "abcdefghijklmnopqrstuvwxya"
	none = "Not found"
)

func ask(t *testing.T, pages http.Handler, method, path string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody)
	for name, value := range header {
		request.Header.Set(name, value)
	}

	recorder := httptest.NewRecorder()
	pages.ServeHTTP(recorder, request)

	return recorder
}

func open(t *testing.T) http.Handler {
	t.Helper()

	return assert.Must(site.New(func(request *http.Request) bool { return request.Header.Get("Cookie") == "in" }))(t)
}

func TestEveryAddressHasItsPage(t *testing.T) {
	t.Parallel()

	pages := open(t)
	signed := map[string]string{"Cookie": "in"}

	for _, test := range []struct {
		path   string
		header map[string]string
		status int
		title  string
	}{
		{"/", nil, http.StatusOK, "Sign in"},
		{"/", signed, http.StatusOK, "Send"},
		{"/sent", nil, http.StatusSeeOther, ""},
		{"/sent", signed, http.StatusOK, "Sent"},
		{"/requests", signed, http.StatusOK, "Requests"},
		{"/t/" + id, nil, http.StatusOK, "Files for you"},
		{"/T/" + strings.ToUpper(id), nil, http.StatusOK, "Files for you"},
		{"/r/" + id, nil, http.StatusOK, "Send files"},
		{"/i/" + id, nil, http.StatusOK, "Inbox"},
		{"/t/", nil, http.StatusNotFound, none},
		{"/t/a/b", nil, http.StatusNotFound, none},
		{"/send.html", nil, http.StatusNotFound, none},
		{"/assets/x/send.js", nil, http.StatusNotFound, none},
		{"/assets/../../go.mod", nil, http.StatusNotFound, none},
	} {
		got := ask(t, pages, http.MethodGet, test.path, test.header)
		assert.Equal(t, test.path, got.Code, test.status)

		if test.title != "" {
			assert.Contains(t, got.Body.String(), "<title>"+test.title+" - sendroom</title>")
		}

		if test.status == http.StatusOK {
			assert.Contains(t, got.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
			assert.Contains(t, got.Header().Get("Cache-Control"), "private")
		}
	}

	assert.Equal(t, "another method", ask(t, pages, http.MethodPost, "/", nil).Code, http.StatusMethodNotAllowed)
	assert.Equal(t, "only the head", ask(t, pages, http.MethodHead, "/x", nil).Body.Len(), 0)
}

// Both pages of the start have the same address. A browser that asks whether its copy is still good must not keep the
// one from before the sign in.
func TestTwoPagesOfOneAddressAreNotMixedUp(t *testing.T) {
	t.Parallel()

	pages := open(t)
	tag := ask(t, pages, http.MethodGet, "/", nil).Header().Get("ETag")
	assert.Equal(t, "the same page", ask(t, pages, http.MethodGet, "/", map[string]string{"If-None-Match": tag}).Code, http.StatusNotModified)
	assert.Equal(t, "another page", ask(t, pages, http.MethodGet, "/", map[string]string{"If-None-Match": tag, "Cookie": "in"}).Code, http.StatusOK)
}

func TestFilesOfThePagesAreKept(t *testing.T) {
	t.Parallel()

	pages := open(t)
	page := ask(t, pages, http.MethodGet, "/t/"+id, nil).Body.String()
	found := regexp.MustCompile(`"(/assets/[0-9a-f]{16}/[^"]+)"`).FindAllStringSubmatch(page, -1)
	assert.True(t, "there are some", len(found) > 3)

	for _, one := range found {
		got := ask(t, pages, http.MethodGet, one[1], map[string]string{"Accept-Encoding": "br, gzip"})
		assert.Equal(t, one[1], got.Code, http.StatusOK)
		assert.Contains(t, got.Header().Get("Cache-Control"), "immutable")

		packed := assert.Must(io.ReadAll(assert.Must(gzip.NewReader(got.Body))(t)))(t)
		assert.Equal(t, "packed and plain", string(packed), ask(t, pages, http.MethodGet, one[1], nil).Body.String())

		if strings.HasSuffix(one[1], ".js") {
			assert.Contains(t, got.Header().Get("Content-Security-Policy"), "script-src 'self'", "connect-src 'self'")
			assert.Contains(t, got.Header().Get("Content-Type"), "text/javascript")
		}
	}

	// This one is asked for by its name, so it has to be looked at each time.
	got := ask(t, pages, http.MethodGet, "/download.js", nil)
	assert.Equal(t, "the worker", got.Code, http.StatusOK)
	assert.Equal(t, "the worker", got.Header().Get("Cache-Control"), "no-cache")
	assert.Contains(t, ask(t, pages, http.MethodGet, "/licenses.md", nil).Body.String(), "age-encryption")
}
