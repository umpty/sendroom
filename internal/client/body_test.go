package client //nolint:testpackage // no server can make a transport hold on to a body for certain

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/umpty/sendroom/internal/assert"
)

// hasty gives an answer before it has read the body, and keeps the body.
type hasty struct{ body io.ReadCloser }

func (h *hasty) RoundTrip(request *http.Request) (*http.Response, error) {
	h.body = request.Body

	if _, err := io.CopyN(io.Discard, request.Body, 2); err != nil {
		return nil, err //nolint:wrapcheck // the test sees it
	}

	answer := httptest.NewRecorder()
	answer.WriteHeader(http.StatusOK)

	return answer.Result(), nil
}

func TestNothingReadsABodyAfterTheAnswer(t *testing.T) {
	t.Parallel()

	transport := &hasty{}
	made := assert.Must(New("http://127.0.0.1:1", &Options{}))(t)
	made.http.Transport = transport

	told := 0
	answer := assert.Must(made.ask(t.Context(), &call{method: http.MethodPatch, body: []byte("hello"), moving: func(done int) { told = done }}))(t) //nolint:bodyclose // it is closed below
	assert.OK(t, answer.Body.Close())

	rest, err := io.ReadAll(transport.body)
	assert.True(t, "nothing is left to read", len(rest) == 0 && err != nil)
	assert.Equal(t, "nobody is told", told, 2)
}

// HTTP/2 makes one frame of what it gets, and nobody sees a part of a frame.
func TestABodyGivesLittleAtATime(t *testing.T) {
	t.Parallel()

	body := &watched{rest: bytes.NewReader(make([]byte, 1<<20)), moving: func(int) {}}
	assert.Equal(t, "at once", assert.Must(body.Read(make([]byte, 1<<20)))(t), frameBytes)
}
