package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/server"
)

const (
	patience = time.Minute
	listen   = "listen"
	data     = "data"
	minFree  = "min-free"
)

// record is a log that can be read while it is written.
type record struct {
	mutex sync.Mutex
	text  strings.Builder
}

func (r *record) Write(text []byte) (int, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	return r.text.Write(text) //nolint:wrapcheck // it never fails
}

func (r *record) String() string {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	return r.text.String()
}

func parse(change map[string]string) (*server.Settings, error) {
	settings, err := server.Parse(func(option string) string {
		if text, found := change[option]; found {
			return text
		}

		for _, one := range server.SettingList() {
			if one.Option == option {
				return one.Default
			}
		}

		return ""
	})
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}

	return settings, nil
}

func TestSettings(t *testing.T) {
	t.Parallel()

	settings := assert.Must(parse(map[string]string{data: "x", "max-expiry": "12h", "max-storage": "2T", minFree: "0", "key-share": "80%"}))(t)
	assert.Equal(t, "settings", *settings, server.Settings{Listen: "127.0.0.1:8080", Data: "x", Longest: 12 * time.Hour, MaxStorage: 2 << 40, KeyShare: 80})

	for option, texts := range map[string][]string{
		listen:        {"", "8080", "x:y", "x:0:1", ":70000"},
		"max-expiry":  {"", "x", "0d", "xd", "9999d", "1s", "-5h", "99999h"},
		"max-storage": {"", "x", "-1", "5X", "1GG", "99999999T"},
		minFree:       {"G"},
		"key-share":   {"", "0", "101", "x"},
	} {
		for _, text := range texts {
			_, err := parse(map[string]string{option: text})
			assert.True(t, option+" "+text+" is refused", err != nil && strings.Contains(err.Error(), "--"+option))
		}
	}

	_, err := parse(map[string]string{listen: "", minFree: "x"})
	assert.Contains(t, err.Error(), "--listen", "--min-free")
}

func TestTheUsualPlaceOfTheData(t *testing.T) {
	// It changes the environment, so nothing runs next to it.
	directory := t.TempDir()
	t.Setenv("XDG_DATA_HOME", directory)
	t.Setenv("LOCALAPPDATA", directory)
	assert.Equal(t, "from the environment", assert.Must(server.DataDirectory(""))(t), filepath.Join(directory, "sendroom"))

	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("HOME", directory)
	t.Setenv("USERPROFILE", directory)
	assert.Contains(t, assert.Must(server.DataDirectory(""))(t), directory, "sendroom")

	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")

	_, err := server.DataDirectory("")
	assert.True(t, "without a home", err != nil)
}

func ask(t *testing.T, address string, header map[string]string) (status int, answered http.Header) {
	t.Helper()

	request := assert.Must(http.NewRequestWithContext(t.Context(), http.MethodGet, address, http.NoBody))(t)
	for name, value := range header {
		request.Header.Set(name, value)
	}

	response, err := http.DefaultClient.Do(request)
	assert.OK(t, err)

	assert.OK(t, response.Body.Close())

	return response.StatusCode, response.Header
}

// start runs a server until stop is called, which returns how it ended.
func start(t *testing.T, log *record) (address string, stop func() error) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	settings := assert.Must(parse(map[string]string{listen: "127.0.0.1:0", data: t.TempDir(), minFree: "0"}))(t)
	ended := make(chan error, 1)

	go func() { ended <- server.Run(ctx, settings, "v0", slog.New(slog.NewJSONHandler(log, nil))) }()

	var match []string
	for until := time.Now().Add(patience); match == nil && time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		match = regexp.MustCompile(`"address":"([^"]+)"`).FindStringSubmatch(log.String())
	}

	return match[1], func() error {
		cancel()

		return <-ended
	}
}

func TestNobodyIsWaitedForLong(t *testing.T) {
	t.Parallel()

	address, stop := start(t, &record{})
	began := time.Now()

	for what, text := range map[string]string{
		"a head": "GET / HTTP/1.1\r\nHost: x",
		"a body": "POST /api/v1/session HTTP/1.1\r\nHost: localhost\r\nContent-Length: 100\r\n\r\n{",
	} {
		conn := assert.Must((&net.Dialer{}).DialContext(t.Context(), "tcp", address))(t)
		assert.Must(io.WriteString(conn, text))(t)
		assert.OK(t, conn.SetReadDeadline(time.Now().Add(patience)))

		_, err := io.ReadAll(conn)
		assert.True(t, "it ends "+what, err == nil && time.Since(began) < patience)
		assert.OK(t, conn.Close())
	}

	assert.OK(t, stop())
}

func TestRunsUntilItIsTold(t *testing.T) {
	t.Parallel()

	log := &record{}
	host, stop := start(t, log)
	address := "http://" + host
	status, header := ask(t, address+"/readyz", nil)
	assert.Equal(t, "ready", status, http.StatusOK)
	assert.Equal(t, "without HTTPS", header.Get("Strict-Transport-Security"), "")
	assert.Equal(t, "guesses", header.Get("X-Content-Type-Options"), "nosniff")
	assert.Contains(t, header.Get("Content-Security-Policy"), "default-src 'none'")

	_, header = ask(t, address+"/healthz", map[string]string{"X-Forwarded-Proto": "https"})
	assert.Contains(t, header.Get("Strict-Transport-Security"), "max-age=")

	assert.OK(t, stop())

	for line := range strings.Lines(log.String()) {
		assert.True(t, "the log is JSON", json.Valid([]byte(line)))
	}
}

func TestSaysWhyItDoesNotStart(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "file")
	assert.OK(t, os.WriteFile(file, nil, 0o600))

	for _, change := range []map[string]string{
		{listen: "192.0.2.1:1", data: t.TempDir()},
		{data: file},
	} {
		err := server.Run(t.Context(), assert.Must(parse(change))(t), "v0", slog.New(slog.DiscardHandler))
		assert.True(t, "an error", err != nil)
	}
}
