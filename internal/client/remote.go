package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// remote reads sealed bytes from the server at any place. Whoever reads on where the last call ended gets it from the
// same answer. When the connection breaks it asks again for what is missing.
type remote struct {
	ctx    context.Context //nolint:containedctx // io.ReaderAt has no place for it
	client *Client
	path   string
	proof  string
	size   int64

	body io.ReadCloser
	at   int64
	stop func()
}

// ReadAt is only called by one goroutine.
func (r *remote) ReadAt(into []byte, offset int64) (int, error) {
	if offset >= r.size {
		return 0, io.EOF
	}

	wanted := into[:min(int64(len(into)), r.size-offset)]
	done := 0

	err := r.client.insist(r.ctx, func() (bool, error) {
		count, err := r.some(wanted[done:], offset+int64(done))
		done += count

		return count > 0, err
	})
	if err != nil {
		return done, err
	}

	if len(wanted) < len(into) {
		return done, io.EOF
	}

	return done, nil
}

func (r *remote) some(into []byte, offset int64) (int, error) {
	if len(into) == 0 {
		return 0, nil
	}

	if r.body == nil || r.at != offset {
		if err := r.ask(offset); err != nil {
			return 0, err
		}
	}

	count := 0

	for count < len(into) {
		watch := time.AfterFunc(quiet, r.stop)
		length, err := r.body.Read(into[count:])

		watch.Stop()

		count += length
		r.at += int64(length)

		if err != nil && count < len(into) {
			r.close()

			return count, &connectionError{err}
		}
	}

	return count, nil
}

func (r *remote) ask(offset int64) error {
	r.close()

	ctx, cancel := context.WithCancel(r.ctx)

	response, err := r.client.ask(ctx, &call{ //nolint:bodyclose // it is read from later, and closed in close
		method: http.MethodGet, path: r.path, proof: r.proof, header: http.Header{"Range": {fmt.Sprintf("bytes=%d-", offset)}},
	})
	if err != nil {
		cancel()

		return err
	}

	r.body, r.at, r.stop = response.Body, offset, cancel

	if response.StatusCode != http.StatusPartialContent || response.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, r.size-1, r.size) {
		r.close()

		return errAnswer
	}

	return nil
}

func (r *remote) close() {
	if r.body == nil {
		return
	}

	r.stop()

	body := r.body
	r.body = nil

	if body.Close() != nil {
		// What did not arrive is asked for again, whatever went wrong with this answer.
		return
	}
}

// whole reads something small, such as a list of files.
func (c *Client) whole(ctx context.Context, path, proof string, size int64) ([]byte, error) {
	if size < 1 || size > largest {
		return nil, errAnswer
	}

	from := &remote{ctx: ctx, client: c, path: path, proof: proof, size: size}
	defer from.close()

	content := make([]byte, size)
	if _, err := from.ReadAt(content, 0); err != nil && !errors.Is(err, io.EOF) { //nolint:contextcheck // it is in the struct
		return nil, err
	}

	return content, nil
}
