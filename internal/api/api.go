package api

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/umpty/sendroom/internal/door"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/share"
	"github.com/umpty/sendroom/internal/vault"
	"github.com/umpty/sendroom/internal/visitor"
)

const (
	sessionPath  = "session"
	transferPath = "transfers/{id}"

	bodyBytes = 64 << 10
	bodyTime  = 10 * time.Second
	// quietTime is how long an upload or a download can say nothing.
	quietTime = 60 * time.Second

	// What is claimed by all of these together is less than the connections that a server has.
	allUploads   = 350
	keyUploads   = 100
	allInvited   = 150
	eachInvited  = 50
	allDownloads = 750
	eachDownload = 50
	allOthers    = 250
	eachOther    = 50

	visitorGuesses  = 10
	visitorRefill   = 10 * time.Minute
	transferGuesses = 100
	transferRefill  = 24 * time.Hour
)

// Options say what the interface works with.
type Options struct {
	Vault *vault.Vault
	// Longest is how long a transfer can be kept.
	Longest time.Duration
	Now     func() time.Time
	Log     *slog.Logger
}

// API answers requests.
type API struct {
	options Options
	mux     *http.ServeMux

	// invited are uploads to requests, whose links anybody may have by now.
	uploads, invited, downloads, others *share.Places

	// guesses are wrong proofs, counted for each visitor and for each transfer.
	guesses, targets *visitor.Purse
}

// New makes the interface.
func New(options *Options) *API {
	api := &API{
		options: *options,
		mux:     http.NewServeMux(),
		uploads: share.New(allUploads, keyUploads), invited: share.New(allInvited, eachInvited), downloads: share.New(allDownloads, eachDownload), others: share.New(allOthers, eachOther),
		guesses: visitor.NewPurse(visitorGuesses, visitorRefill), targets: visitor.NewPurse(transferGuesses, transferRefill),
	}

	for _, route := range api.routes() {
		api.mux.HandleFunc(route.method+" "+Prefix+route.path, func(writer http.ResponseWriter, request *http.Request) {
			if err := route.answer(writer, request); err != nil {
				api.fail(writer, request, err)
			}
		})
	}

	api.mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		api.fail(writer, request, problem(http.StatusNotFound, TypeGone, "there is no such address or method"))
	})

	return api
}

type route struct {
	method, path string
	answer       func(http.ResponseWriter, *http.Request) error
}

func (a *API) routes() []route {
	return []route{
		{http.MethodPost, sessionPath, a.signIn},
		{http.MethodGet, sessionPath, a.withKey(a.account)},
		{http.MethodDelete, sessionPath, a.signOut},
		{http.MethodGet, "transfers", a.withKey(a.listTransfers)},
		{http.MethodPut, transferPath, a.withKey(a.createTransfer)},
		{http.MethodDelete, transferPath, a.deleteTransfer},
		{http.MethodGet, "transfers/{id}/upload", a.uploadState},
		{http.MethodPatch, "transfers/{id}/upload", a.upload},
		{http.MethodGet, transferPath, a.showTransfer},
		{http.MethodGet, "transfers/{id}/index", a.index},
		{http.MethodPut, "transfers/{id}/downloads/{ticket}", a.startDownload},
		{http.MethodDelete, "transfers/{id}/downloads/{ticket}", a.finishDownload},
		{http.MethodGet, "transfers/{id}/content", a.content},
		{http.MethodGet, "requests", a.withKey(a.listRequests)},
		{http.MethodPut, "requests/{id}", a.withKey(a.createRequest)},
		{http.MethodDelete, "requests/{id}", a.withKey(a.deleteRequest)},
		{http.MethodGet, "requests/{id}/invitation", a.invitation},
		{http.MethodPut, "requests/{id}/transfers/{transfer}", a.createForRequest},
		{http.MethodGet, "requests/{id}/transfers", a.inbox},
	}
}

// Routes lists the methods and paths, so that the document can be held against them.
func Routes() []string {
	routes := (&API{}).routes()
	names := make([]string, 0, len(routes))

	for _, route := range routes {
		names = append(names, route.method+" "+route.path)
	}

	slices.Sort(names)

	return names
}

func (a *API) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	a.mux.ServeHTTP(writer, request)
}

// bearer returns the proof that a request carries.
func bearer(request *http.Request) string {
	proof, found := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if !found {
		return ""
	}

	return proof
}

// id reads a name from the path. A name that cannot be one is answered like one that is not there.
func id(request *http.Request, name string) (string, error) {
	text := request.PathValue(name)
	if !format.ValidID(text) {
		return "", vault.ErrGone
	}

	return text, nil
}

// guess checks the proof of a receiver. Whoever has the link could try passwords, so wrong ones cost something. Whoever
// has no link costs nothing, because he could use up what the others have. Somebody whose download began knew the
// password, and is not held up by those who do not.
func guess(a *API, request *http.Request, name string, check func(proof string) (vault.Transfer, error)) (vault.Transfer, error) {
	proof, ticket := shown(request)
	if err := a.options.Vault.Knock(name, proof); err != nil {
		return vault.Transfer{}, err //nolint:wrapcheck // it is turned into an answer
	}

	if ticket != "" && a.options.Vault.Began(name, ticket) {
		return check(proof)
	}

	from, to, now := visitor.Of(request), &visitor.Visitor{Network: name}, a.options.Now()
	if a.guesses.Spent(&from, now)+1.0/visitorGuesses > 1 || a.targets.Spent(to, now)+1.0/transferGuesses > 1 {
		return vault.Transfer{}, problem(http.StatusTooManyRequests, TypeGuesses, "too many wrong passwords, wait some minutes")
	}

	result, err := check(proof)
	if errors.Is(err, vault.ErrTyped) {
		a.guesses.Take(&from, 1, now)
		a.targets.Take(to, 1, now)
	}

	return result, err
}

// shown takes apart what a receiver shows: the proofs of the link and of its password, and the ticket of a download that
// began, with dots between them.
func shown(request *http.Request) (proof, ticket string) {
	all := bearer(request)

	link, rest, _ := strings.Cut(all, ".")
	if access, ticket, found := strings.Cut(rest, "."); found {
		return link + "." + access, ticket
	}

	return all, ""
}

// place takes a place for whoever is known by now, and keeps the connection open for him.
func place(places *share.Places, owner string, request *http.Request) (func(), error) {
	leave, found := places.Take(owner)
	if !found {
		return nil, problem(http.StatusTooManyRequests, TypeBusy, "too much at once, try again soon")
	}

	door.Claim(request.Context())

	return leave, nil
}

// read takes a small body. It is only called for strangers when the body cannot say more than who they are.
func read(writer http.ResponseWriter, request *http.Request, into any) error {
	control := http.NewResponseController(writer)
	if err := control.SetReadDeadline(time.Now().Add(bodyTime)); err != nil {
		return problem(http.StatusServiceUnavailable, TypeBusy, "try again later")
	}

	body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, bodyBytes))
	if _, large := errors.AsType[*http.MaxBytesError](err); large {
		return problem(http.StatusRequestEntityTooLarge, TypeLarge, "the body is too large")
	}

	if err != nil {
		return problem(http.StatusRequestTimeout, TypeTime, "the request did not arrive in time")
	}

	if err := control.SetReadDeadline(time.Time{}); err != nil {
		return problem(http.StatusServiceUnavailable, TypeBusy, "try again later")
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(into); err != nil || decoder.More() {
		return invalid("the body is not the JSON that belongs here")
	}

	return nil
}

// ownPage refuses what another site made a browser send. Programs send neither of these headers.
func ownPage(request *http.Request) error {
	if site := request.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return problem(http.StatusForbidden, TypeForeign, "this came from another site")
	}

	origin := request.Header.Get("Origin")
	if origin == "" {
		return nil
	}

	if address, err := url.Parse(origin); err != nil || !strings.EqualFold(address.Host, request.Host) {
		return problem(http.StatusForbidden, TypeForeign, "this came from another site")
	}

	return nil
}

func loopback(host string) bool {
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = host
	}

	address := net.ParseIP(strings.Trim(name, "[]"))

	return strings.EqualFold(name, "localhost") || address != nil && address.IsLoopback()
}

func validHash(text string) bool {
	data, err := hex.DecodeString(text)

	return err == nil && len(data)*2 == len(vault.Hash("")) && hex.EncodeToString(data) == text
}
