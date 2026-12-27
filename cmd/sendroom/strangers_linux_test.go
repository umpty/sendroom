package main_test

import (
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests attack a server from outside, in every way that needs neither a key nor a link. Other systems than Linux
// refuse connections by themselves when so many come at once.

// storm opens connections that send the start of a request and then nothing.
type storm struct {
	name, start string
}

const perSecond = 1500

func storms() []storm {
	const path = "abcdefghijklmnopqrstuvwxya"

	head := func(method, path, more string) string {
		return method + " /api/v1/" + path + " HTTP/1.1\r\nHost: localhost\r\n" + more + "Content-Type: application/json\r\nContent-Length: 1000\r\n\r\n{"
	}

	return []storm{
		{"nothing", ""},
		{"half a head", "GET / HTTP/1.1\r\nHost: local"},
		{"half a sign in", head("POST", "session", "Origin: http://localhost\r\nSec-Fetch-Site: same-origin\r\n")},
		{"half an announcement", head("PUT", "transfers/"+path, "Authorization: Bearer wrong\r\n")},
		{"half an upload", head("PATCH", "transfers/"+path+"/upload", "Authorization: Bearer wrong\r\nUpload-Offset: 0\r\n")},
	}
}

// rage goes on until it is stopped, and then tells how many connections there were in a second.
func (s storm) rage(t *testing.T, dial func() (net.Conn, error)) (stop func() int) {
	t.Helper()

	var (
		work   sync.WaitGroup
		mutex  sync.Mutex
		opened int
	)

	began := time.Now()
	done := make(chan struct{})
	one := func() {
		conn, err := dial()
		if err != nil {
			return
		}

		over := make(chan struct{})

		go func() {
			select {
			case <-done:
			case <-over:
			}

			_ = conn.Close() //nolint:errcheck // the other side may have closed it
		}()

		defer close(over)

		if _, err := io.WriteString(conn, s.start); err != nil {
			return
		}

		mutex.Lock()
		opened++
		mutex.Unlock()

		_, _ = io.Copy(io.Discard, conn) //nolint:errcheck // it stays until the server has enough of it
	}

	work.Go(func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()

		// A machine that is busy misses some ticks, and makes up for them.
		for launched := 0; ; {
			for due := int(time.Since(began).Seconds() * perSecond); launched < due; launched++ {
				work.Go(one)
			}

			select {
			case <-ticker.C:
			case <-done:
				return
			}
		}
	})

	return func() int {
		took := time.Since(began).Seconds()

		close(done)
		work.Wait()

		return int(float64(opened) / took)
	}
}

// ordinary is what somebody with a key and somebody with a link do, and it has to work as if they were alone.
func ordinary(t *testing.T, room *world, client *http.Client, secret string) {
	t.Helper()

	longest := time.Duration(0)

	for number := range 20 {
		began := time.Now()

		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, room.address+"/api/v1/session", strings.NewReader(`{"key":"`+secret+`"}`))
		check(t, err)

		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", room.address)
		request.Header.Set("Sec-Fetch-Site", "same-origin")

		response, err := client.Do(request)
		if err != nil {
			t.Errorf("sign in %d: %v", number, err)

			continue
		}

		check(t, response.Body.Close())

		if response.StatusCode != http.StatusOK {
			t.Errorf("sign in %d: %s", number, response.Status)
		}

		longest = max(longest, time.Since(began))
	}

	began := time.Now()
	source := room.file("film.bin", 50*megabyte)
	sent := room.must("", send, source)
	target := filepath.Join(room.home, "got-"+filepath.Base(t.Name()))
	room.must(sent, get, output, target)
	room.same(source, filepath.Join(target, "film.bin"))
	t.Logf("longest sign in %v, 50 MB there and back %v", longest.Round(time.Millisecond), time.Since(began).Round(time.Millisecond))
}

func TestStrangersDoNotStopTheOthers(t *testing.T) {
	t.Parallel()

	for _, test := range storms() {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			room := newWorld(t)
			room.login()

			stop := test.rage(t, func() (net.Conn, error) {
				return (&net.Dialer{Timeout: patience}).DialContext(t.Context(), "tcp", strings.TrimPrefix(room.address, "http://"))
			})

			time.Sleep(3 * time.Second)
			ordinary(t, room, &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}, strings.TrimSpace(room.must("", key, "add", "page")))
			t.Logf("%d unfinished ones in a second, memory of the server %d MB", stop(), peak(t, room.server.Process.Pid))
		})
	}
}
