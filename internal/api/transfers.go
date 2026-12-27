package api

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/vault"
)

const (
	pageLength    = 100
	mostDownloads = 1000
	// largestTransfer is more than any disk has, and far from where numbers in JSON lose digits.
	largestTransfer = 1 << 50
	largestList     = 2 * format.LargestIndex
)

func view(one *vault.Transfer) *Transfer {
	return &Transfer{
		ID: one.ID, Request: one.Request, Size: one.Size, IndexSize: one.Index, Received: one.Received,
		Created: one.Created, Expires: one.End(), Limit: one.Limit, Used: one.Used,
	}
}

func (n *NewTransfer) check() error {
	switch {
	case n.IndexSize < 1 || n.IndexSize > largestList || n.Size <= n.IndexSize:
		return invalid("the sizes do not fit")
	case n.Size > largestTransfer:
		return problem(http.StatusRequestEntityTooLarge, TypeLarge, "this is too large")
	case !validHash(n.UploadHash):
		return invalid("upload_hash is not a SHA-256")
	default:
		return nil
	}
}

func (a *API) createTransfer(writer http.ResponseWriter, request *http.Request, key *vault.Key) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	var wanted NewTransfer
	if problem := read(writer, request, &wanted); problem != nil {
		return problem
	}

	keep, err := a.keep(wanted.Keep)
	if err != nil {
		return err
	}

	switch {
	case !validHash(wanted.LinkHash) || !validHash(wanted.AccessHash):
		return invalid("link_hash and access_hash are two SHA-256")
	case wanted.LinkHash == wanted.AccessHash:
		return invalid("link_hash and access_hash are the same")
	case wanted.Downloads < 0 || wanted.Downloads > mostDownloads:
		return invalid("downloads is 0 to " + strconv.Itoa(mostDownloads))
	}

	return a.create(writer, &wanted, &vault.Transfer{ID: name, Owner: key.ID, Link: wanted.LinkHash, Access: wanted.AccessHash, Keep: keep, Limit: wanted.Downloads})
}

// keep reads for how long something is kept.
func (a *API) keep(seconds int64) (time.Duration, error) {
	longest := int64(a.options.Longest / time.Second)
	if seconds < 60 || seconds > longest {
		return 0, invalid("keep is 60 to " + strconv.FormatInt(longest, 10) + " seconds")
	}

	return time.Duration(seconds) * time.Second, nil
}

func (a *API) create(writer http.ResponseWriter, wanted *NewTransfer, transfer *vault.Transfer) error {
	if err := wanted.check(); err != nil {
		return err
	}

	transfer.Size, transfer.Index, transfer.Upload = wanted.Size, wanted.IndexSize, wanted.UploadHash

	created, err := a.options.Vault.Create(transfer)
	if err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	a.reply(writer, http.StatusCreated, view(&created))

	return nil
}

func (a *API) uploadState(writer http.ResponseWriter, request *http.Request) error {
	transfer, err := a.uploading(request)
	if err != nil {
		return err
	}

	a.reply(writer, http.StatusOK, view(&transfer))

	return nil
}

func (a *API) uploading(request *http.Request) (vault.Transfer, error) {
	name, err := id(request, "id")
	if err != nil {
		return vault.Transfer{}, err
	}

	return a.options.Vault.ForUpload(name, bearer(request)) //nolint:wrapcheck // it is turned into an answer
}

// upload takes the next bytes of a transfer.
func (a *API) upload(writer http.ResponseWriter, request *http.Request) error {
	transfer, err := a.uploading(request)
	if err != nil {
		return err
	}

	offset, err := strconv.ParseInt(request.Header.Get("Upload-Offset"), 10, 64)
	if err != nil || offset < 0 {
		return invalid("Upload-Offset is missing or not a number")
	}

	if request.ContentLength < 0 {
		return problem(http.StatusLengthRequired, TypeInvalid, "Content-Length is missing")
	}

	places, owner := a.uploads, transfer.Owner
	if transfer.Request != "" {
		places, owner = a.invited, transfer.Request
	}

	leave, err := place(places, owner, request)
	if err != nil {
		return err
	}
	defer leave()

	control := http.NewResponseController(writer)
	interrupt := func() {
		if control.SetReadDeadline(time.Unix(1, 0)) != nil {
			// The connection is closed already, which ends the reading too.
			return
		}
	}

	state, err := a.options.Vault.Append(transfer.ID, offset, request.ContentLength, &patient{request.Body, control.SetReadDeadline}, interrupt)
	if errors.Is(err, vault.ErrOffset) {
		return &Problem{Type: TypeOffset, Title: vault.ErrOffset.Error(), Status: http.StatusConflict, Received: &state.Received}
	}

	if err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	a.reply(writer, http.StatusOK, view(&state))

	return nil
}

// patient reads as long as something comes.
type patient struct {
	io.Reader

	until func(time.Time) error
}

func (p *patient) Read(into []byte) (int, error) {
	if err := p.until(time.Now().Add(quietTime)); err != nil {
		return 0, err
	}

	return p.Reader.Read(into) //nolint:wrapcheck // io.EOF has to stay what it is
}

func (a *API) showTransfer(writer http.ResponseWriter, request *http.Request) error {
	transfer, err := a.reading(request)
	if err != nil {
		return err
	}

	a.reply(writer, http.StatusOK, view(&transfer))

	return nil
}

func (a *API) reading(request *http.Request) (vault.Transfer, error) {
	name, err := id(request, "id")
	if err != nil {
		return vault.Transfer{}, err
	}

	return guess(a, request, name, func(proof string) (vault.Transfer, error) {
		return a.options.Vault.ForReading(name, proof)
	})
}

func (a *API) index(writer http.ResponseWriter, request *http.Request) error {
	transfer, err := a.reading(request)
	if err != nil {
		return err
	}

	proof, _ := shown(request)

	content, err := a.options.Vault.List(transfer.ID, proof)
	if err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	return a.send(writer, request, transfer.ID, content)
}

func (a *API) startDownload(writer http.ResponseWriter, request *http.Request) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	hash := request.PathValue("ticket")
	if !validHash(hash) {
		return invalid("the ticket is not a SHA-256")
	}

	transfer, err := guess(a, request, name, func(proof string) (vault.Transfer, error) {
		return a.options.Vault.Start(name, proof, hash)
	})
	if err != nil {
		return err
	}

	a.reply(writer, http.StatusOK, view(&transfer))

	return nil
}

func (a *API) finishDownload(writer http.ResponseWriter, request *http.Request) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	if vault.Hash(bearer(request)) != request.PathValue("ticket") {
		return vault.ErrDenied
	}

	if err := a.options.Vault.Finish(name, bearer(request)); err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	writer.WriteHeader(http.StatusNoContent)

	return nil
}

func (a *API) content(writer http.ResponseWriter, request *http.Request) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	content, err := a.options.Vault.Content(name, bearer(request))
	if err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	return a.send(writer, request, name, content)
}

// send gives out sealed bytes, or the part of them that was asked for.
func (a *API) send(writer http.ResponseWriter, request *http.Request, owner string, content *vault.Content) error {
	defer func() {
		if err := content.Close(); err != nil {
			a.options.Log.Error("a file is not closed", "error", err)
		}
	}()

	leave, err := place(a.downloads, owner, request)
	if err != nil {
		return err
	}
	defer leave()

	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Cache-Control", "no-store")
	http.ServeContent(&steady{ResponseWriter: writer, until: http.NewResponseController(writer).SetWriteDeadline}, request, "", time.Time{}, content)

	return nil
}

// steady writes as long as the other side takes something.
type steady struct {
	http.ResponseWriter

	until func(time.Time) error
}

func (s *steady) Write(data []byte) (int, error) {
	if err := s.until(time.Now().Add(quietTime)); err != nil {
		return 0, err
	}

	return s.ResponseWriter.Write(data) //nolint:wrapcheck // passed through unchanged
}

// deleteTransfer is for whoever sent it, for the key that made it, and for the inbox it is in.
func (a *API) deleteTransfer(writer http.ResponseWriter, request *http.Request) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	if err := a.mayDelete(request, name); err != nil {
		return err
	}

	if err := a.options.Vault.Remove(name); err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	writer.WriteHeader(http.StatusNoContent)

	return nil
}

func (a *API) mayDelete(request *http.Request, name string) error {
	if key, err := a.key(request); err == nil {
		transfers, _ := a.options.Vault.Owned(key.ID)
		if !slices.ContainsFunc(transfers, func(one vault.Transfer) bool { return one.ID == name }) {
			return vault.ErrGone
		}

		return nil
	}

	if _, err := a.uploading(request); err == nil || errors.Is(err, vault.ErrGone) {
		return err
	}

	transfer, err := a.reading(request)
	if err == nil && transfer.Request == "" {
		// The receiver of a link takes what there is, and no more.
		return vault.ErrDenied
	}

	return err
}

func (a *API) listTransfers(writer http.ResponseWriter, request *http.Request, key *vault.Key) error {
	transfers, _ := a.options.Vault.Owned(key.ID)
	a.reply(writer, http.StatusOK, pageOf(transfers, request))

	return nil
}

func pageOf(transfers []vault.Transfer, request *http.Request) *Transfers {
	chosen, next := page(transfers, request, func(one *vault.Transfer) (time.Time, string) { return one.Created, one.ID })
	list := &Transfers{Transfers: make([]Transfer, 0, len(chosen)), Next: next}

	for index := range chosen {
		list.Transfers = append(list.Transfers, *view(&chosen[index]))
	}

	return list
}

// page cuts a list that is in the order of time and name. The part starts after a place in that order, so it does not
// matter whether what was there is deleted by now.
func page[T any](all []T, request *http.Request, place func(*T) (time.Time, string)) (part []T, next string) {
	mark := func(one *T) string {
		created, name := place(one)

		return created.UTC().Format("20060102150405.000000000") + "-" + name
	}

	if after := request.URL.Query().Get("after"); after != "" {
		all = slices.DeleteFunc(slices.Clone(all), func(one T) bool { return mark(&one) <= after })
	}

	if len(all) <= pageLength {
		return all, ""
	}

	return all[:pageLength], mark(&all[pageLength-1])
}
