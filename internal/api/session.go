package api

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/umpty/sendroom/internal/vault"
)

const (
	// The browser only sends the first one over HTTPS, and only takes it from this host.
	secureCookie = "__Host-sendroom"
	plainCookie  = "sendroom"
)

var errSignIn = problem(http.StatusUnauthorized, TypeSignIn, "this needs a key")

func cookie(request *http.Request) string {
	names := []string{secureCookie}
	if loopback(request.Host) {
		// Elsewhere another site of the same domain could have set the plain one.
		names = append(names, plainCookie)
	}

	for _, name := range names {
		if found, err := request.Cookie(name); err == nil {
			return found.Value
		}
	}

	return ""
}

// SignedIn tells whether a browser has a session.
func (a *API) SignedIn(request *http.Request) bool {
	_, err := a.fromSession(request)

	return err == nil
}

func (a *API) fromSession(request *http.Request) (vault.Key, error) {
	token := cookie(request)
	if token == "" {
		return vault.Key{}, vault.ErrDenied
	}

	id, err := a.options.Vault.Sessions.Find(token)
	if err != nil {
		return vault.Key{}, err //nolint:wrapcheck // it is compared
	}

	return a.options.Vault.Keys.ByID(id) //nolint:wrapcheck // it is compared
}

// key finds out whose request it is.
func (a *API) key(request *http.Request) (vault.Key, error) {
	var (
		key vault.Key
		err error
	)

	if proof := bearer(request); proof != "" {
		key, err = a.options.Vault.Keys.Find(proof)
	} else {
		if err = ownPage(request); err != nil && request.Method != http.MethodGet {
			return vault.Key{}, err
		}

		key, err = a.fromSession(request)
	}

	if errors.Is(err, vault.ErrDenied) {
		return vault.Key{}, errSignIn
	}

	return key, err
}

// withKey is for everything that needs a key.
func (a *API) withKey(next func(http.ResponseWriter, *http.Request, *vault.Key) error) func(http.ResponseWriter, *http.Request) error {
	return func(writer http.ResponseWriter, request *http.Request) error {
		key, err := a.key(request)
		if err != nil {
			return err
		}

		leave, err := place(a.others, key.ID, request)
		if err != nil {
			return err
		}
		defer leave()

		return next(writer, request, &key)
	}
}

func (a *API) signIn(writer http.ResponseWriter, request *http.Request) error {
	if err := ownPage(request); err != nil {
		return err
	}

	secure := strings.HasPrefix(request.Header.Get("Origin"), "https://")
	if !secure && !loopback(request.Host) {
		return problem(http.StatusForbidden, TypeInsecure, "signing in needs HTTPS")
	}

	var wanted NewSession
	if err := read(writer, request, &wanted); err != nil {
		return err
	}

	key, err := a.options.Vault.Keys.Find(strings.TrimSpace(wanted.Key))
	if errors.Is(err, vault.ErrDenied) {
		return problem(http.StatusForbidden, TypeDenied, "this key is not known")
	}

	if err != nil {
		return err //nolint:wrapcheck // it goes to the log as it is
	}

	token := rand.Text() + rand.Text()
	if err := a.options.Vault.Sessions.Begin(token, key.ID); err != nil {
		a.options.Log.Error("a session only lasts until the server stops", "error", err)
	}

	setCookie(writer, secure, token, vault.SessionLife)

	return a.account(writer, request, &key)
}

func setCookie(writer http.ResponseWriter, secure bool, token string, life time.Duration) { //nolint:revive // there are two cookies
	name := plainCookie
	if secure {
		name = secureCookie
	}

	http.SetCookie(writer, &http.Cookie{ //nolint:gosec // without HTTPS it only gets here on this machine
		Name: name, Value: token, Path: "/", MaxAge: int(life / time.Second), Secure: secure, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func (a *API) signOut(writer http.ResponseWriter, request *http.Request) error {
	if err := ownPage(request); err != nil {
		return err
	}

	if token := cookie(request); token != "" && a.SignedIn(request) {
		if err := a.options.Vault.Sessions.End(token); err != nil {
			a.options.Log.Error("the disk still has a session that ended", "error", err)
		}
	}

	setCookie(writer, true, "", -time.Second)
	setCookie(writer, false, "", -time.Second)
	writer.WriteHeader(http.StatusNoContent)

	return nil
}

func (a *API) account(writer http.ResponseWriter, _ *http.Request, key *vault.Key) error {
	room, err := a.options.Vault.Allowance(key.ID)
	if err != nil {
		return err //nolint:wrapcheck // it goes to the log as it is
	}

	a.reply(writer, http.StatusOK, &Account{Name: key.Name, Longest: int64(a.options.Longest / time.Second), Room: room})

	return nil
}
