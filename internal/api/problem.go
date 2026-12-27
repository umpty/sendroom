package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/umpty/sendroom/internal/vault"
)

// The types of problems. A program can rely on them.
const (
	problemPrefix = "urn:sendroom:"

	TypeInvalid   = problemPrefix + "invalid"
	TypeSignIn    = problemPrefix + "sign-in"
	TypeDenied    = problemPrefix + "denied"
	TypeTyped     = problemPrefix + "wrong-password"
	TypeForeign   = problemPrefix + "foreign-site"
	TypeInsecure  = problemPrefix + "insecure"
	TypeGone      = problemPrefix + "gone"
	TypePartial   = problemPrefix + "not-complete"
	TypeUsed      = problemPrefix + "used-up"
	TypeClosed    = problemPrefix + "closed"
	TypeTaken     = problemPrefix + "taken"
	TypeOffset    = problemPrefix + "offset"
	TypeLarge     = problemPrefix + "too-large"
	TypeQuota     = problemPrefix + "request-full"
	TypeFull      = problemPrefix + "no-room"
	TypeShare     = problemPrefix + "key-full"
	TypeBusy      = problemPrefix + "busy"
	TypeGuesses   = problemPrefix + "too-many-tries"
	TypeTime      = problemPrefix + "too-slow"
	TypeUnhandled = problemPrefix + "failure"

	busySeconds  = "10"
	guessSeconds = "600"
)

func problem(status int, kind, title string) *Problem {
	return &Problem{Type: kind, Title: title, Status: status}
}

func invalid(title string) *Problem { return problem(http.StatusBadRequest, TypeInvalid, title) }

// known turns what the vault says into an answer.
func known(err error) (*Problem, bool) {
	for _, one := range []struct {
		err    error
		status int
		kind   string
	}{
		{vault.ErrGone, http.StatusNotFound, TypeGone},
		{vault.ErrDenied, http.StatusForbidden, TypeDenied},
		{vault.ErrTyped, http.StatusForbidden, TypeTyped},
		{vault.ErrPartial, http.StatusConflict, TypePartial},
		{vault.ErrUsed, http.StatusGone, TypeUsed},
		{vault.ErrClosed, http.StatusGone, TypeClosed},
		{vault.ErrTaken, http.StatusConflict, TypeTaken},
		{vault.ErrOffset, http.StatusConflict, TypeOffset},
		{vault.ErrLong, http.StatusRequestEntityTooLarge, TypeLarge},
		{vault.ErrQuota, http.StatusRequestEntityTooLarge, TypeQuota},
		{vault.ErrShare, http.StatusInsufficientStorage, TypeShare},
		{vault.ErrFull, http.StatusInsufficientStorage, TypeFull},
		{vault.ErrBroken, http.StatusRequestTimeout, TypeTime},
	} {
		if errors.Is(err, one.err) {
			return problem(one.status, one.kind, one.err.Error()), true
		}
	}

	return nil, false
}

func (a *API) fail(writer http.ResponseWriter, request *http.Request, err error) {
	answer, ok := errors.AsType[*Problem](err)
	if !ok {
		answer, ok = known(err)
	}

	if !ok || answer.Type == TypeFull {
		a.options.Log.Error("a request failed", "method", request.Method, "route", request.Pattern, "error", err)
	}

	if !ok {
		answer = problem(http.StatusInternalServerError, TypeUnhandled, "the server failed, its log says why")
	}

	switch answer.Type {
	case TypeBusy, TypeFull:
		writer.Header().Set("Retry-After", busySeconds)
	case TypeGuesses:
		writer.Header().Set("Retry-After", guessSeconds)
	default:
	}

	// What is left of the body is not read, so the connection cannot be used again.
	if request.ContentLength != 0 {
		writer.Header().Set("Connection", "close")
	}

	a.write(writer, "application/problem+json", answer.Status, answer)
}

func (a *API) reply(writer http.ResponseWriter, status int, value any) {
	a.write(writer, "application/json", status, value)
}

func (a *API) write(writer http.ResponseWriter, kind string, status int, value any) {
	text, err := json.Marshal(value)
	if err != nil {
		a.options.Log.Error("an answer has no text", "error", err)
		writer.WriteHeader(http.StatusInternalServerError)

		return
	}

	// A large upload took all of the time that a request has at first.
	if err := http.NewResponseController(writer).SetWriteDeadline(time.Now().Add(bodyTime)); err != nil {
		writer.Header().Set("Connection", "close")
	}

	writer.Header().Set("Content-Type", kind)
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)

	if _, err := writer.Write(append(text, '\n')); err != nil {
		// Whoever asked is gone.
		return
	}
}
