package main_test

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

// screen is a terminal with somebody in front of it.
type screen struct {
	*os.File

	mutex sync.Mutex
	shown strings.Builder
}

func (s *screen) watch() {
	block := make([]byte, 4096)

	for {
		count, err := s.Read(block)
		if err != nil {
			return
		}

		s.mutex.Lock()
		s.shown.Write(block[:count])
		s.mutex.Unlock()
	}
}

func (s *screen) text() string {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.shown.String()
}

// interact runs a program in a terminal and answers its questions.
func (w *world) interact(answers [][2]string, arguments ...string) (code int, shown string) {
	w.t.Helper()

	outside, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	check(w.t, err)
	check(w.t, unix.IoctlSetPointerInt(int(outside.Fd()), unix.TIOCSPTLCK, 0))

	number, err := unix.IoctlGetInt(int(outside.Fd()), unix.TIOCGPTN)
	check(w.t, err)

	inside, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	check(w.t, err)

	watched := &screen{File: outside}

	var work sync.WaitGroup

	work.Go(watched.watch)

	command := w.command([]string{"TERM=xterm"}, arguments...)
	command.Stdin, command.Stdout, command.Stderr = inside, inside, inside
	check(w.t, command.Start())
	check(w.t, inside.Close())

	for _, one := range answers {
		wait(w.t, one[0], func() bool { return strings.HasSuffix(watched.text(), one[0]) })

		_, err := outside.WriteString(one[1] + "\n")
		check(w.t, err)
	}

	if err := command.Wait(); err != nil {
		w.t.Log(err)
	}

	work.Wait()
	check(w.t, outside.Close())

	return command.ProcessState.ExitCode(), watched.text()
}

func TestAsksInATerminal(t *testing.T) {
	t.Parallel()

	room := newWorld(t)
	secret := strings.TrimSpace(room.must("", key, "add", "me"))

	code, shown := room.interact([][2]string{{"Key: ", secret}}, login, room.address)
	if code != 0 {
		t.Errorf("exit code %d", code)
	}

	contains(t, "login", shown, "Signed in")
	lacks(t, "login", shown, secret)

	path := room.file("a", 30*megabyte)

	const (
		password = "correct horse"
		question = "Password: "
	)

	code, shown = room.interact([][2]string{{question, password}, {"Password again: ", password}}, send, "--password", path)
	contains(t, "send", shown, "Sending ", "% ", "Sent 1 file", "#p")
	lacks(t, "send", shown, password)

	if code != 0 {
		t.Errorf("exit code %d", code)
	}

	_, link, _ := strings.Cut(shown, room.address)
	link = room.address + strings.Fields(link)[0]

	target := t.TempDir()
	code, shown = room.interact([][2]string{{"Link: ", link}, {question, password}}, get, output, target)
	contains(t, "get", shown, "Receiving ", "31.5 MB")

	if code != 0 {
		t.Errorf("exit code %d", code)
	}

	code, shown = room.interact([][2]string{{question, password}, {"Password again: ", "x"}}, send, "--password", path)
	contains(t, "two passwords", shown, "not the same")

	if code != 1 {
		t.Errorf("exit code %d", code)
	}

	id := strings.Fields(room.must("", list))[0]

	code, shown = room.interact([][2]string{{"[y/N] ", ""}}, "delete", id)
	contains(t, "delete", shown, "not done")

	if code != 1 {
		t.Errorf("exit code %d", code)
	}

	if code, shown = room.interact([][2]string{{"[y/N] ", "y"}}, "delete", id); code != 0 {
		t.Errorf("exit code %d: %s", code, shown)
	}
}
