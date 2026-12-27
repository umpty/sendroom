package main_test

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAnswersArguments(t *testing.T) {
	t.Parallel()

	room := newWorld(t)

	for _, test := range []struct {
		name, input    string
		arguments      []string
		code           int
		stdout, stderr string
	}{
		{name: "nothing", stdout: "Usage:"},
		{name: "help", arguments: []string{"--help"}, stdout: "Exit codes:"},
		{name: "help of a command", arguments: []string{send, "-h"}, stdout: "--expires"},
		{name: "version", arguments: []string{"--version"}, stdout: "sendroom "},
		{name: "unknown command", arguments: []string{"snd"}, code: 2, stderr: "did you mean send"},
		{name: "strange command", arguments: []string{"xyzzy"}, code: 2, stderr: "unknown command"},
		{name: "unknown option", arguments: []string{get, "--x"}, code: 2, stderr: "usage: sendroom get"},
		{name: "nothing to send", arguments: []string{send}, code: 2, stderr: "usage: sendroom send"},
		{name: "too many arguments", arguments: []string{list, "x"}, code: 2, stderr: "usage: sendroom list"},
		{name: "strange time", arguments: []string{send, "--expires", "soon", "x"}, code: 2, stderr: "needs a time"},
		{name: "strange number", arguments: []string{send, "--downloads", "-1", "x"}, code: 2, stderr: "0 to 1000"},
		{name: "two things at once", arguments: []string{send, "--to-request", "--password", "x"}, code: 2, stderr: "password"},
		{name: "missing file", arguments: []string{send, "missing"}, code: 1, stderr: `"missing"`},
		{name: "no server", arguments: []string{list}, code: 1, stderr: "sendroom login"},
		{name: "strange server", arguments: []string{login, "send.example.org"}, code: 2, stderr: "https://send.example.org"},
		{name: "server without HTTPS", arguments: []string{login, "http://send.example.org"}, code: 1, stderr: "HTTPS"},
		{name: "no key", arguments: []string{login, room.address}, code: 1, stderr: "SENDROOM_KEY"},
		{name: "wrong key", input: "sendroom_x\n", arguments: []string{login, room.address}, code: 1, stderr: "does not know this key"},
		{name: "strange link", input: "x\n", arguments: []string{get}, code: 1, stderr: "not a link"},
		{name: "no link", arguments: []string{get}, code: 1, stderr: "SENDROOM_LINK"},
		{name: "strange size", arguments: []string{request, "--size", "many"}, code: 2, stderr: "needs a size"},
		{name: "no room", arguments: []string{request, "--size", "10K"}, code: 2, stderr: "at least 1M"},
		{name: "strange count", arguments: []string{request, "--uploads", "0"}, code: 2, stderr: "1 to 1000"},
		{name: "strange name", arguments: []string{"delete", "x"}, code: 2, stderr: "sendroom list"},
		{name: "strange setting", arguments: []string{serve, listenOption, "x", "--min-free", "y"}, code: 2, stderr: "--min-free"},
		{name: "a second server", arguments: []string{serve, listenOption, "127.0.0.1:0"}, code: 1, stderr: "another sendroom"},
		{name: "key without a name", arguments: []string{key, "add"}, code: 2, stderr: "usage: sendroom key add"},
		{name: "strange name of a key", arguments: []string{key, "add", "a b"}, code: 1, stderr: "a name has"},
		{name: "unknown key", arguments: []string{key, "remove", "x"}, code: 1, stderr: "no key"},
		{name: "logout", arguments: []string{"logout"}, stderr: "nothing to forget"},
		{name: "completion", arguments: []string{"completion", "bash"}, stdout: "bash completion"},
	} {
		done := room.run(test.input, test.arguments...)
		if done.code != test.code {
			t.Errorf("%s: exit code %d, want %d", test.name, done.code, test.code)
		}

		contains(t, test.name, done.stdout, test.stdout)
		contains(t, test.name, done.stderr, test.stderr)

		if test.stdout == "" && done.stdout != "" || test.stderr == "" && done.stderr != "" {
			t.Errorf("%s: %+v", test.name, done)
		}
	}
}

func TestSendsAndGets(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	room.login()

	large, small := room.file("large.bin", 5*megabyte), room.file("photos/a b.jpg", 1000)
	link := room.must("", send, "--quiet", "--downloads", "2", large, filepath.Dir(small))
	contains(t, "link", link, room.address+"/t/", "#k")

	done := room.run(link, get, "--list")
	contains(t, "list", done.stdout, "5.2 MB\tlarge.bin\n", "1.0 kB\tphotos/a b.jpg\n")

	target := filepath.Join(t.TempDir(), "new", "directory")
	done = room.run(link, get, "--output", target)
	contains(t, "saved", done.stdout, filepath.Join(target, "photos", "a b.jpg"))
	room.same(large, filepath.Join(target, "large.bin"))
	room.same(small, filepath.Join(target, "photos", "a b.jpg"))

	done = room.run(link, get, "--output", target)
	contains(t, "again", done.stderr, "Already there")
	check(t, os.WriteFile(filepath.Join(target, "large.bin"), []byte("mine"), 0o600))

	done = room.run(link, get, "--output", target)
	contains(t, "in the way", done.stderr, `"large.bin" is there already`)

	if done.code != 1 {
		t.Errorf("exit code %d", done.code)
	}

	listed := objects(t, room.must("", list, "--json"))
	if len(listed) != 1 || listed[0]["used"] != 1.0 || listed[0]["kind"] != "transfer" {
		t.Errorf("list: %v", listed)
	}

	got := objects(t, room.with([]string{"SENDROOM_LINK=" + link}, "", get, "--json", output, t.TempDir()).stdout)
	if files, ok := got[0]["files"].([]any); !ok || len(files) != 2 {
		t.Errorf("get: %v", got)
	}

	done = room.run(link, get)
	contains(t, "used up", done.stderr, "all downloads are used")
	lacks(t, "no secret in a message", done.stderr, strings.Split(strings.TrimSpace(link), "#")[1])

	for _, one := range []result{room.run("", get, strings.TrimSpace(link)), room.run("", "delete", strings.TrimSpace(link))} {
		if one.code != 2 {
			t.Errorf("a link as an argument: %+v", one)
		}

		lacks(t, "a link as an argument", one.stderr, strings.Split(strings.TrimSpace(link), "#")[1])
	}
}

func TestSaysWhetherADownloadGoesOn(t *testing.T) {
	t.Parallel()

	const advice = "goes on where it stopped"

	room := newWorld(t)
	room.login()

	link := room.must("", send, "--downloads", "1", room.file("a", 300*megabyte))
	target := t.TempDir()
	getting := room.command([]string{"SENDROOM_LINK=" + strings.TrimSpace(link)}, get, output, target)

	var stderr strings.Builder

	getting.Stderr = &stderr
	prepare(getting)
	check(t, getting.Start())
	wait(t, "a part of the download", func() bool {
		found, err := filepath.Glob(filepath.Join(target, ".sendroom-*", "part-0"))
		check(t, err)

		return len(found) > 0
	})

	done := room.run(link, get, output, t.TempDir())
	contains(t, "too late", done.stderr, "no downloads left")
	lacks(t, "too late", done.stderr, advice)
	check(t, interrupt(getting.Process))

	if getting.Wait() != nil {
		contains(t, "stopped", stderr.String(), advice)
	}
}

// known is the proof that somebody has a link, whatever its password is. docs/format.md says how it is made.
func known(t *testing.T, link string) string {
	t.Helper()

	_, typed, _ := strings.Cut(strings.TrimSpace(link), "#k")

	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(typed))
	check(t, err)

	proof, err := hkdf.Key(sha256.New, secret, nil, "sendroom/v1/link", 32)
	check(t, err)

	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(proof))
}

func TestTheOnlyDownloadGoesOnWhateverOthersTry(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	room.login()

	path := room.file("a", 300*megabyte)
	link := room.must("", send, "--downloads", "1", path)
	target := t.TempDir()
	getting := room.command([]string{"SENDROOM_LINK=" + strings.TrimSpace(link)}, get, output, target)
	prepare(getting)
	check(t, getting.Start())
	wait(t, "a part of the download", func() bool {
		found, err := filepath.Glob(filepath.Join(target, ".sendroom-*", "part-0"))
		check(t, err)

		return len(found) > 0
	})
	check(t, getting.Process.Kill())

	if getting.Wait() == nil {
		t.Skip("the download was faster than this test")
	}

	_, rest, _ := strings.Cut(link, "/t/")
	id, _, _ := strings.Cut(rest, "#")
	proof := known(t, link)
	status := 0

	for number := range 101 {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, room.address+"/api/v1/transfers/"+id, http.NoBody)
		check(t, err)
		request.Header.Set("Authorization", "Bearer "+proof+".wrong")
		request.Header.Set("X-Forwarded-For", "198.51.100."+strconv.Itoa(number))

		response, err := http.DefaultClient.Do(request)
		check(t, err)
		check(t, response.Body.Close())

		status = response.StatusCode
	}

	if status != http.StatusTooManyRequests {
		t.Fatalf("the wrong passwords are not used up: %d", status)
	}

	contains(t, "somebody else", room.run(link, get, output, t.TempDir()).stderr, "too many wrong passwords")
	room.must(link, get, output, target)
	room.same(path, filepath.Join(target, "a"))
}

func TestPasswords(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	room.login()

	path := room.file("a", 10)
	if done := room.run("short\n", send, "--password", path); done.code != 1 {
		t.Errorf("a short password: %+v", done)
	}

	link := room.must("correct horse\n", send, "--password", path)
	contains(t, "link", link, "#p")

	done := room.run(link+"correct hose\n", get, "--list")
	contains(t, "wrong password", done.stderr, "the password is wrong")
	contains(t, "right password", room.must(link+"correct horse\n", get, "--list"), "a\n")

	done = room.with([]string{"SENDROOM_PASSWORD=correct horse"}, link, get, "--list")
	contains(t, "from the environment", done.stdout, "a\n")
}

func TestNamesTheThingsItDoesNotSend(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == windowsName {
		t.Skip("Windows makes no symbolic links without rights")
	}

	room := newWorld(t)
	room.login()

	directory := filepath.Dir(room.file("d/a", 10))
	check(t, os.Symlink("a", directory+"/evil\x1b[2J\u202elink"))
	check(t, os.Mkdir(filepath.Join(directory, "empty"), 0o700))
	room.file("d/two\nlines", 1)
	contains(t, "nothing yet", room.run("", list).stderr, "Nothing is there")

	done := room.run("", send, directory)
	if done.code != 1 || done.stdout != "" {
		t.Errorf("it sent a part: %+v", done)
	}

	contains(t, "skipped", done.stderr, "a symbolic link", `d/two\nlines" is named in a way`, "--skip", `\x1b[2J\u202e`)

	done = room.run("", send, "--quiet", "--skip", directory)
	contains(t, "skipped", done.stderr, "a symbolic link", "1 empty directory")
	contains(t, "listed", room.must(done.stdout, "get", "--list"), "d/a\n")
}

func TestRequests(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	room.login()

	links := objects(t, room.must("", request, "--json", "--title", "Photos of the trip", "--uploads", "2"))[0]
	give, keep, id := fmt.Sprintln(links["send"]), fmt.Sprintln(links["inbox"]), fmt.Sprint(links["id"])

	contains(t, "text", room.must("", request), "Give away: "+room.address+"/r/", "Keep:      "+room.address+"/i/")
	contains(t, "empty", room.run(keep, get).stderr, "Nothing else is there")

	path := room.file("a", 1000)
	guest := *room
	guest.home = t.TempDir()

	done := guest.run(give, send, "--to-request", path)
	contains(t, "sent", done.stderr, `"Photos of the trip"`, "Sent 1 file")

	if done.code != 0 || done.stdout != "" {
		t.Errorf("sent: %+v", done)
	}

	target := t.TempDir()
	contains(t, "got", room.must(keep, get, "--output", target), "1.0 kB\t"+target)

	saved, err := filepath.Glob(filepath.Join(target, "*", "a"))
	check(t, err)
	room.same(path, saved[0])
	contains(t, "again", room.run(keep, get, "--output", target).stderr, "Already there")

	// One that cannot be saved does not stand in the way of another one.
	second := room.file("b", 1000)
	guest.must(give, send, "--to-request", second)
	check(t, os.Remove(saved[0]))
	check(t, os.WriteFile(saved[0], []byte("mine"), 0o600))

	done = room.run(keep, get, "--output", target)
	contains(t, "one is in the way", done.stderr, "not saved: ", "is there already", "not everything")

	if done.code != 1 {
		t.Errorf("exit code %d", done.code)
	}

	others, err := filepath.Glob(filepath.Join(target, "*", "b"))
	check(t, err)

	if len(others) != 1 {
		t.Fatal("the other one is not there")
	}

	room.same(second, others[0])

	contains(t, "the wrong link", room.run(give, get).stderr, "send --to-request")
	contains(t, "the wrong link", guest.run(keep, send, "--to-request", path).stderr, "sendroom get")

	contains(t, "list", room.must("", list), id+"\trequest", "for "+id)

	done = room.run("", "delete", id)
	if done.code != 2 {
		t.Errorf("deleted without a question: %+v", done)
	}

	room.must("", "delete", "--yes", id)
	lacks(t, "list", room.must("", list), id)

	done = room.run("", "delete", "--yes", id)
	contains(t, "deleted twice", done.stderr, "there is nothing here")
}

func TestGoesOnAfterItWasStopped(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	room.login()

	path := room.file("large.bin", 200*megabyte)

	sending := room.command(nil, send, path)
	prepare(sending)
	check(t, sending.Start())

	var arrived []string

	wait(t, "a part of the upload", func() bool {
		found, err := filepath.Glob(filepath.Join(room.data, "transfers", "*", "content"))
		check(t, err)

		arrived = found

		return len(found) > 0
	})
	check(t, sending.Process.Kill())

	if sending.Wait() == nil {
		t.Skip("the upload was faster than this test")
	}

	// The server goes away in the middle too, without a chance to say goodbye.
	check(t, room.server.Process.Kill())

	if room.server.Wait() == nil {
		t.Fatal("the server ended by itself")
	}

	room.serve()

	done := room.run("", send, path)
	contains(t, "it goes on", done.stderr, "Going on where it stopped")
	contains(t, "the same transfer", done.stdout, filepath.Base(filepath.Dir(arrived[0])))

	target := t.TempDir()
	getting := room.command([]string{"SENDROOM_LINK=" + strings.TrimSpace(done.stdout)}, get, "--output", target)
	prepare(getting)
	check(t, getting.Start())
	wait(t, "a part of the download", func() bool {
		found, err := filepath.Glob(filepath.Join(target, ".sendroom-*", "part-0"))
		check(t, err)

		return len(found) > 0
	})
	check(t, getting.Process.Kill())

	if getting.Wait() == nil {
		t.Skip("the download was faster than this test")
	}

	room.must(done.stdout, "get", output, target)
	room.same(path, filepath.Join(target, "large.bin"))
	contains(t, "one download", room.must("", list), "1 download\n")
}

func TestStopsWhenToldTo(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == windowsName {
		t.Skip("Windows has another way to stop programs")
	}

	room := newWorld(t)
	room.login()

	path := room.file("large.bin", 300*megabyte)

	var stderr strings.Builder

	sending := room.command(nil, send, path)
	sending.Stderr = &stderr
	check(t, sending.Start())
	wait(t, "a part of the upload", func() bool {
		found, err := filepath.Glob(filepath.Join(room.data, "transfers", "*", "content"))
		check(t, err)

		return len(found) > 0
	})
	check(t, interrupt(sending.Process))

	err := sending.Wait()
	if err == nil {
		t.Skip("the upload was faster than this test")
	}

	if sending.ProcessState.ExitCode() != 128+int(syscall.SIGINT) {
		t.Errorf("exit code %d: %s", sending.ProcessState.ExitCode(), stderr.String())
	}

	contains(t, "what to do", stderr.String(), "stopped", "The same command goes on")
}

func TestTheServerSaysHowItIs(t *testing.T) {
	t.Parallel()

	room := newWorld(t)

	for path, want := range map[string]int{"/healthz": 200, "/readyz": 200, "/x": 404, "/api/v1/x": 404, "/api/v1/transfers": 401} {
		if status, content := room.get(path); status != want {
			t.Errorf("%s: %d %s", path, status, content)
		}
	}

	listen := "SENDROOM_LISTEN=" + strings.TrimPrefix(room.address, "http://")
	if done := room.with([]string{listen}, "", "health"); done.code != 0 {
		t.Errorf("health: %+v", done)
	}

	contains(t, "log", room.logged(), "nobody can send yet")
	room.stop()

	if done := room.with([]string{listen}, "", "health"); done.code != 1 {
		t.Errorf("health of nothing: %+v", done)
	}

	room.serve("--max-storage", "1")

	if done := room.with([]string{listen}, "", "health"); done.code != 0 {
		t.Errorf("health of a small server: %+v", done)
	}

	room.login()
	contains(t, "no room", room.run("", send, room.file("a", 1)).stderr, "no room")
}

func TestKeysFromTheOutside(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	text := strings.TrimSpace(room.must("", key, "add", "anna"))
	contains(t, "keys", room.must("", key, list), "anna\t")
	lacks(t, "keys", room.must("", key, list), text)

	path := room.file("a", 10)
	environment := []string{"SENDROOM_SERVER=" + room.address, "SENDROOM_KEY=" + text}

	if done := room.with(environment, "", send, path); done.code != 0 {
		t.Errorf("send with the environment: %+v", done)
	}

	contains(t, "a wrong key", room.run("x", login, room.address).stderr, "does not know this key")
	room.must(text, login, room.address)
	contains(t, "another server", room.with([]string{"SENDROOM_SERVER=http://127.0.0.1:1"}, "", list).stderr, "there is no key for http://127.0.0.1:1")
	room.must("", key, "remove", "anna")
	contains(t, "a key that was taken away", room.run("", list).stderr, "Sign in again")
	room.must("", "logout")
	contains(t, "after logout", room.run("", list).stderr, "no server is known")
}

func TestStopsQuietlyWhenOutputIsClosed(t *testing.T) {
	t.Parallel()

	room := newWorld(t)

	reader, writer, err := os.Pipe()
	check(t, err)
	t.Cleanup(func() { check(t, writer.Close()) })
	check(t, reader.Close())

	var stderr strings.Builder

	command := room.command(nil, key, "add", "x")
	command.Stdout, command.Stderr = writer, &stderr
	err = command.Run()

	if runtime.GOOS == windowsName {
		check(t, err)
	} else if !killedBy(err, syscall.SIGPIPE) {
		t.Errorf("run: %v, want %v", err, syscall.SIGPIPE)
	}

	if stderr.String() != "" {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestStartsQuickly(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	fastest := patience

	for range 20 {
		began := time.Now()

		check(t, exec.Command(room.command(nil).Path, "--version").Run()) //nolint:noctx // it ends by itself
		fastest = min(fastest, time.Since(began))
	}

	if fastest > time.Second {
		t.Errorf("it takes %s", fastest)
	}
}
