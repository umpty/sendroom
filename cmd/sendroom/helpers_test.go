package main_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	patience = time.Minute
	megabyte = 1 << 20

	windowsName  = "windows"
	serve        = "serve"
	listenOption = "--listen"
	send         = "send"
	get          = "get"
	list         = "list"
	login        = "login"
	key          = "key"
	output       = "--output"
	request      = "request"
)

// One test at a time: the programs write their coverage to the same directory, and two at once get in each other's way.
//
//nolint:gochecknoglobals // it guards a directory that all tests share
var coverage sync.Mutex

func check(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func contains(t *testing.T, what, text string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s: %q is missing in %q", what, part, text)
		}
	}
}

func lacks(t *testing.T, what, text string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if strings.Contains(text, part) {
			t.Errorf("%s: %q is in %q", what, part, text)
		}
	}
}

//nolint:gochecknoglobals // building takes long, and every test uses the same program
var build = sync.OnceValues(func() (string, error) {
	if made := os.Getenv("SENDROOM_TEST_PROGRAM"); made != "" {
		return made, nil
	}

	directory, err := os.MkdirTemp("", "sendroom-test-")
	if err != nil {
		return "", err //nolint:wrapcheck // the caller stops at any error
	}

	binary := filepath.Join(directory, "sendroom")
	if runtime.GOOS == windowsName {
		binary += ".exe"
	}

	arguments := []string{"build", "-o", binary}
	if os.Getenv("GOCOVERDIR") != "" {
		arguments = append(arguments, "-cover", "-covermode=atomic")
	}

	said, err := exec.CommandContext(context.Background(), "go", arguments...).CombinedOutput()
	if err != nil {
		return "", errors.New(string(said)) //nolint:err113 // it is what the compiler says
	}

	return binary, nil
})

func TestMain(m *testing.M) {
	code := m.Run()

	if binary, err := build(); err == nil && binary != os.Getenv("SENDROOM_TEST_PROGRAM") {
		if err := os.RemoveAll(filepath.Dir(binary)); err != nil {
			code = 1
		}
	}

	os.Exit(code)
}

// world is a machine with a server and somebody who uses it.
type world struct {
	t       *testing.T
	home    string
	data    string
	address string
	server  *exec.Cmd
	log     *os.File
	// more goes into the environment of every command.
	more []string
}

type result struct {
	code           int
	stdout, stderr string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	coverage.Lock()
	t.Cleanup(coverage.Unlock)

	made := &world{t: t, home: t.TempDir(), data: t.TempDir()}
	made.serve()
	t.Cleanup(func() { made.stop() })

	return made
}

func (w *world) command(environment []string, arguments ...string) *exec.Cmd {
	w.t.Helper()

	binary, err := build()
	check(w.t, err)

	command := exec.CommandContext(context.WithoutCancel(w.t.Context()), binary, arguments...)
	command.Env = append(os.Environ(), "HOME="+w.home, "XDG_CONFIG_HOME="+w.home, "XDG_STATE_HOME="+w.home, "XDG_DATA_HOME=", "LOCALAPPDATA="+w.home,
		"SENDROOM_DATA="+w.data, "SENDROOM_MIN_FREE=0")
	command.Env = append(append(command.Env, w.more...), environment...)

	return command
}

// serve starts the server, at the address it had before.
func (w *world) serve(arguments ...string) {
	w.t.Helper()

	listen := "127.0.0.1:0"
	if w.address != "" {
		listen = strings.TrimPrefix(w.address, "http://")
	}

	log, err := os.CreateTemp(w.t.TempDir(), "log-")
	check(w.t, err)

	w.log = log
	w.server = w.command(nil, append([]string{serve, listenOption, listen}, arguments...)...)
	w.server.Stdout, w.server.Stderr = log, os.Stderr
	prepare(w.server)
	check(w.t, w.server.Start())

	found := regexp.MustCompile(`"address":"([^"]+)"`)

	wait(w.t, "the server", func() bool {
		match := found.FindStringSubmatch(w.logged())
		if match == nil {
			return false
		}

		w.address = "http://" + match[1]

		return true
	})
}

func (w *world) logged() string {
	w.t.Helper()

	content, err := os.ReadFile(w.log.Name())
	check(w.t, err)

	return string(content)
}

func (w *world) stop() {
	w.t.Helper()

	if w.server == nil {
		return
	}

	check(w.t, interrupt(w.server.Process))

	if err := w.server.Wait(); err != nil {
		w.t.Errorf("the server ended with %v\n%s", err, w.logged())
	}

	check(w.t, w.log.Close())

	w.server = nil
}

func wait(t *testing.T, what string, holds func() bool) {
	t.Helper()

	for until := time.Now().Add(patience); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if holds() {
			return
		}
	}

	t.Fatalf("waited in vain for %s", what)
}

// run runs a command to its end.
func (w *world) run(input string, arguments ...string) result {
	w.t.Helper()

	return w.with(nil, input, arguments...)
}

func (w *world) with(environment []string, input string, arguments ...string) result {
	w.t.Helper()

	var stdout, stderr strings.Builder

	command := w.command(environment, arguments...)
	command.Stdin, command.Stdout, command.Stderr = strings.NewReader(input), &stdout, &stderr

	code := 0

	if err := command.Run(); err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			w.t.Fatal(err)
		}

		code = exit.ExitCode()
	}

	return result{code, stdout.String(), stderr.String()}
}

// must runs a command that has to succeed and returns what it prints.
func (w *world) must(input string, arguments ...string) string {
	w.t.Helper()

	done := w.run(input, arguments...)
	if done.code != 0 {
		w.t.Fatalf("%v: %+v", arguments, done)
	}

	return done.stdout
}

func (w *world) login() {
	w.t.Helper()
	w.must(w.must("", key, "add", "me"), login, w.address)
}

// file makes a file in the home of the user.
func (w *world) file(name string, size int) string {
	w.t.Helper()

	path := filepath.Join(w.home, "files", filepath.FromSlash(name))
	check(w.t, os.MkdirAll(filepath.Dir(path), 0o700))

	content := make([]byte, size)
	for index := range content {
		content[index] = byte(index*7 + index>>8*13 + index>>16)
	}

	check(w.t, os.WriteFile(path, content, 0o600))

	return path
}

func (w *world) same(one, other string) {
	w.t.Helper()

	first, err := os.ReadFile(one) //nolint:gosec // it is in a directory of the test
	check(w.t, err)

	second, err := os.ReadFile(other) //nolint:gosec // it is in a directory of the test
	check(w.t, err)

	if !bytes.Equal(first, second) {
		w.t.Errorf("%s and %s differ", one, other)
	}
}

func (w *world) get(path string) (status int, content string) {
	w.t.Helper()

	request, err := http.NewRequestWithContext(w.t.Context(), http.MethodGet, w.address+path, http.NoBody)
	check(w.t, err)

	response, err := http.DefaultClient.Do(request)
	check(w.t, err)

	body, err := io.ReadAll(response.Body)
	check(w.t, errors.Join(err, response.Body.Close()))

	return response.StatusCode, string(body)
}

// objects reads what a command printed as JSON, one object in a line.
func objects(t *testing.T, text string) []map[string]any {
	t.Helper()

	var found []map[string]any

	for lines := bufio.NewScanner(strings.NewReader(text)); lines.Scan(); {
		var one map[string]any
		check(t, json.Unmarshal(lines.Bytes(), &one))
		found = append(found, one)
	}

	return found
}

func killedBy(err error, signal syscall.Signal) bool {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}

	status, ok := exit.Sys().(syscall.WaitStatus)

	return ok && status.Signaled() && status.Signal() == signal
}
