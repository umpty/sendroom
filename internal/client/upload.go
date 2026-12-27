package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"filippo.io/age"
	"golang.org/x/sync/errgroup"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/vault"
)

var errBehind = errors.New("the server lost a part of the upload, the same command goes on from there")

const (
	// quiet is how long an upload can stand still before the connection is given up.
	quiet       = 90 * time.Second
	pieceChunks = 256
	pieceBytes  = pieceChunks * format.ChunkSize
)

// Sending is what somebody wants to send.
type Sending struct {
	Files []Source
	// Key is the right to send. Without one there is Request, the link that somebody gave.
	Key     string
	Request *format.Link

	Password  string
	Keep      time.Duration
	Downloads int

	// States is the directory where unfinished uploads are remembered, or empty to forget them.
	States string
	// Progress is told how many bytes arrived of how many, and Continued from where an earlier upload goes on.
	Progress  func(done, all int64)
	Continued func(done, all int64)
}

// Sent is a transfer that is complete.
type Sent struct {
	// Link is missing when it was sent to a request.
	Link    *format.Link
	ID      string
	Expires time.Time
	Size    int64
	Files   int
}

// Send uploads files. An earlier upload of the same files that was cut goes on where it stopped.
func (c *Client) Send(ctx context.Context, wanted *Sending) (*Sent, error) {
	if wanted.Progress == nil {
		wanted.Progress = func(int64, int64) {}
	}

	if wanted.Continued == nil {
		wanted.Continued = func(int64, int64) {}
	}

	upload, transfer, err := c.resume(ctx, wanted)
	if err != nil {
		return nil, err
	}

	if upload == nil {
		if upload, err = c.begin(ctx, wanted); err != nil {
			return nil, err
		}

		transfer = &api.Transfer{Size: upload.size()}
	} else {
		wanted.Continued(transfer.Received, transfer.Size)
	}

	done, err := c.push(ctx, wanted, upload, transfer)
	if err != nil {
		return nil, errors.Join(err, c.giveUp(ctx, upload, err))
	}

	if err := upload.forget(); err != nil {
		return nil, err
	}

	sent := &Sent{ID: upload.ID, Expires: done.Expires, Size: done.Size, Files: len(wanted.Files)}
	if wanted.Request == nil {
		sent.Link = upload.link(c.server)
	}

	return sent, nil
}

// giveUp keeps what is needed to go on, unless the upload can never be completed.
func (c *Client) giveUp(ctx context.Context, one *upload, err error) error {
	if !errors.Is(err, ErrChanged) && !errors.Is(err, errNotSame) {
		return one.leave()
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), answerTime)
	defer cancel()

	if c.exchange(ctx, http.MethodDelete, "transfers/"+one.ID, one.Proof, nil, nil) != nil {
		// The server forgets it by itself, a day after the last byte.
		return one.forget()
	}

	return one.forget()
}

// begin seals the list of files and makes room on the server.
func (c *Client) begin(ctx context.Context, wanted *Sending) (*upload, error) {
	var recipient *age.HybridRecipient

	secret := format.NewSecret()

	room, key, err := enter(&format.Link{Secret: secret}, wanted.Password)
	if err != nil {
		return nil, err
	}

	recipient = key.Recipient()

	if wanted.Request != nil {
		invited, problem := c.Invited(ctx, wanted.Request)
		if problem != nil {
			return nil, problem
		}

		recipient = invited.recipient
	}

	list, err := index(wanted.Files, time.Now())
	if err != nil {
		return nil, err
	}

	sealed, err := list.Seal(recipient)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what is wrong with the files
	}

	content, err := list.Key()
	if err != nil {
		return nil, err //nolint:wrapcheck // it has nothing to add
	}

	sealer, err := format.NewSealer(content.Recipient())
	if err != nil {
		return nil, err //nolint:wrapcheck // it has nothing to add
	}

	started, err := newUpload(c.server, wanted, secret, room, sealed, sealer)
	if err != nil {
		return nil, err
	}

	if err = c.create(ctx, wanted, started, room); err != nil {
		return nil, errors.Join(err, started.forget())
	}

	return started, nil
}

func (c *Client) create(ctx context.Context, wanted *Sending, started *upload, room *format.Room) error {
	announced := &api.NewTransfer{Size: started.size(), IndexSize: int64(len(started.index)), UploadHash: vault.Hash(started.Proof)}

	if wanted.Request == nil {
		announced.LinkHash, announced.AccessHash = vault.Hash(room.Link), vault.Hash(room.Access)
		announced.Keep = int64(wanted.Keep / time.Second)
		announced.Downloads = wanted.Downloads

		return c.exchange(ctx, http.MethodPut, "transfers/"+started.ID, wanted.Key, announced, nil)
	}

	request, _, err := enter(wanted.Request, "")
	if err != nil {
		return err
	}

	return c.exchange(ctx, http.MethodPut, "requests/"+wanted.Request.ID+"/transfers/"+started.ID, request.Access, announced, nil)
}

// Invitation is what somebody asks for.
type Invitation struct {
	Title     string
	Expires   time.Time
	Bytes     int64
	Transfers int

	recipient *age.HybridRecipient
}

// Invited opens the link of a request.
func (c *Client) Invited(ctx context.Context, link *format.Link) (*Invitation, error) {
	room, key, err := enter(link, "")
	if err != nil {
		return nil, err
	}

	var found api.Invitation
	err = c.exchange(ctx, http.MethodGet, "requests/"+link.ID+"/invitation", room.Access, nil, &found)
	if err != nil {
		return nil, err
	}

	card, recipient, err := format.OpenCard(bytes.NewReader(found.Card), key)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what is wrong with the card
	}

	return &Invitation{Title: card.Title, Expires: found.Expires, Bytes: found.Bytes, Transfers: found.Transfers, recipient: recipient}, nil
}

// push sends everything from where the server is.
func (c *Client) push(ctx context.Context, wanted *Sending, from *upload, transfer *api.Transfer) (*api.Transfer, error) {
	files := newReader(from.Files)

	pushed, err := c.pushAll(ctx, wanted, from, files, transfer)

	return pushed, errors.Join(err, files.Close())
}

func (c *Client) pushAll(ctx context.Context, wanted *Sending, from *upload, files io.Reader, transfer *api.Transfer) (*api.Transfer, error) {
	place := &placement{client: c, upload: from, state: *transfer, progress: wanted.Progress, pace: newPace(pieceBytes)}

	if err := place.send(ctx, 0, slices.Concat(from.index, from.seals.Header())); err != nil {
		return nil, err
	}

	// One piece is made while another one is on its way.
	work, ctx := errgroup.WithContext(ctx)
	ready, free := make(chan piece, 1), make(chan []byte, 2) //nolint:mnd // one for each side

	for range cap(free) {
		free <- make([]byte, 0, pieceChunks*format.SealedChunk)
	}

	work.Go(func() error {
		defer close(ready)

		return from.make(ctx, files, transfer.Received, ready, free)
	})
	work.Go(func() error {
		for one := range ready {
			if err := place.send(ctx, one.offset, one.sealed); err != nil {
				return err
			}

			free <- one.sealed
		}

		return nil
	})

	if err := work.Wait(); err != nil {
		return nil, err //nolint:wrapcheck // it is an error of this package
	}

	if !place.state.Complete() {
		return nil, errAnswer
	}

	return &place.state, nil
}

// piece is a part of the sealed bytes, and where it belongs.
type piece struct {
	offset int64
	sealed []byte
}

// make reads the files and seals them, but for the pieces that the server has already.
func (u *upload) make(ctx context.Context, files io.Reader, received int64, ready chan<- piece, free <-chan []byte) error {
	offset := int64(len(u.index) + len(u.seals.Header()))
	chunks := format.Chunks(u.padded())
	plain := make([]byte, pieceBytes)

	for first := int64(0); first < chunks; first += pieceChunks {
		length, err := io.ReadFull(files, plain)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return err //nolint:wrapcheck // it names the file
		}

		// Before a byte leaves, it is written down what it was. After a restart the same number never seals another text.
		if problem := u.vouch(int(first/pieceChunks), sha256.Sum256(plain[:length])); problem != nil {
			return problem
		}

		size := u.seals.Size(int64(length)) - int64(len(u.seals.Header()))
		if offset+size > received {
			select {
			case into := <-free:
				ready <- piece{offset, u.seal(into[:0], first, chunks, plain[:length])}
			case <-ctx.Done():
				return context.Cause(ctx) //nolint:wrapcheck // the reason why somebody stopped it
			}
		}

		offset += size
	}

	return nil
}

// seal seals a piece, which starts with a certain chunk.
func (u *upload) seal(sealed []byte, first, chunks int64, plain []byte) []byte {
	for number := first; ; number++ {
		chunk := plain[:min(len(plain), format.ChunkSize)]
		plain = plain[len(chunk):]
		last := format.Inside

		if number == chunks-1 {
			last = format.Last
		}

		sealed = u.seals.Seal(sealed, uint64(number), last, chunk) //nolint:gosec // it counts up from zero

		if len(plain) == 0 {
			return sealed
		}
	}
}

// placement is where an upload is.
type placement struct {
	client   *Client
	upload   *upload
	state    api.Transfer
	progress func(done, all int64)
	pace     *pace
}

// send brings the server to the end of a piece that starts at an offset. The bytes stay in memory until they arrived,
// so whatever is sent again is the same.
func (p *placement) send(ctx context.Context, offset int64, piece []byte) error {
	end := offset + int64(len(piece))

	if p.state.Received < offset {
		return errBehind
	}

	for p.state.Received < end {
		before := p.state.Received

		err := p.client.insist(ctx, func() (bool, error) {
			if p.state.Received >= end {
				return false, nil
			}

			if p.state.Received < offset {
				return false, errBehind
			}

			rest := piece[p.state.Received-offset:]
			came := p.state.Received
			err := p.patch(ctx, rest[:min(len(rest), p.pace.body)])

			return p.state.Received > came, err
		})
		if err != nil {
			return err
		}

		if p.state.Received == before {
			return errAnswer
		}

		p.progress(p.state.Received, p.state.Size)
	}

	return nil
}

func (p *placement) patch(ctx context.Context, body []byte) error {
	began := time.Now()

	next, err := p.put(ctx, body)
	if err == nil {
		p.pace.sent(len(body), time.Since(began))

		return p.move(next)
	}

	refused, foreign := errors.AsType[*answerError](err)
	if foreign && refused.status == http.StatusRequestEntityTooLarge && p.pace.tooLarge() {
		return &connectionError{err}
	}

	if Is(err, api.TypeOffset) || passing(err) {
		p.pace.slower()

		return p.look(ctx, err)
	}

	return err
}

// look asks the server where the upload is. Something may have arrived without an answer.
func (p *placement) look(ctx context.Context, err error) error {
	elsewhere := Is(err, api.TypeOffset)

	next := p.client.uploadState(ctx, p.upload)

	switch {
	case next == nil && elsewhere:
		return &connectionError{err}
	case next == nil:
		return err
	}

	if wrong := p.move(next); wrong != nil || elsewhere {
		return wrong
	}

	return err
}

func (p *placement) move(next *api.Transfer) error {
	if next.ID != p.upload.ID || next.Size != p.state.Size && p.state.ID != "" {
		return errAnswer
	}

	p.state = *next

	return nil
}

// put sends some bytes. There is no limit in time as long as they move.
func (p *placement) put(ctx context.Context, body []byte) (*api.Transfer, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	watch := time.AfterFunc(quiet, func() { cancel(ErrStalled) })
	defer watch.Stop()

	from := p.state.Received
	moving := func(done int) {
		watch.Reset(quiet)
		p.progress(from+int64(done), p.state.Size)
	}

	response, err := p.client.ask(ctx, &call{
		method: http.MethodPatch, path: "transfers/" + p.upload.ID + "/upload", proof: p.upload.Proof, body: body, moving: moving,
		header: http.Header{"Upload-Offset": {strconv.FormatInt(from, 10)}, "Content-Type": {"application/octet-stream"}},
	})
	if err != nil {
		return nil, err
	}

	next := &api.Transfer{}

	return next, understand(response, next)
}

// uploadState asks once how far an upload is.
func (c *Client) uploadState(ctx context.Context, one *upload) *api.Transfer {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()

	response, err := c.ask(ctx, &call{method: http.MethodGet, path: "transfers/" + one.ID + "/upload", proof: one.Proof})
	if err != nil {
		return nil
	}

	state := &api.Transfer{}
	if understand(response, state) != nil {
		return nil
	}

	return state
}
