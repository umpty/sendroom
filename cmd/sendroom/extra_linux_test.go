package main_test

import (
	"bytes"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// These tests need more than a plain checkout: time, another program, a small file system or a machine that does
// nothing else. The workflow extra gives them all of it.

func needs(t *testing.T, variable string) string {
	t.Helper()

	value := os.Getenv(variable)
	if value == "" {
		t.Skip(variable + " is not set")
	}

	return value
}

// killed runs a command and kills it, or the server, after a while. It tells whether the command came to its end.
func (w *world) killed(after time.Duration, alsoServer bool, environment []string, arguments ...string) (out string, done bool) { //nolint:revive // both happen in the same round
	w.t.Helper()

	var stdout strings.Builder

	command := w.command(environment, arguments...)
	command.Stdout = &stdout
	check(w.t, command.Start())
	time.Sleep(after)

	if alsoServer {
		check(w.t, w.server.Process.Kill())

		if w.server.Wait() == nil {
			w.t.Error("the server ended by itself")
		}

		w.serve()
		time.Sleep(after)
	}

	if err := command.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		w.t.Fatal(err)
	}

	return stdout.String(), command.Wait() == nil
}

func TestIsTheSameAfterManyKills(t *testing.T) { //nolint:paralleltest // it measures time
	kills, err := strconv.Atoi(needs(t, "SENDROOM_KILLS"))
	check(t, err)

	room := newWorld(t)
	room.login()

	path := room.file("large.bin", 200*megabyte)
	link := ""
	uploads, downloads := 0, 0
	soon := func() time.Duration { return rand.N(400 * time.Millisecond) } //nolint:gosec // any number will do

	for round := range kills {
		out, done := room.killed(soon(), round%2 == 0, nil, send, path)
		if done {
			link = out
			uploads++
		}
	}

	if link == "" {
		link = room.must("", send, path)
	}

	target := t.TempDir()

	for round := range kills {
		if _, done := room.killed(soon(), round%2 == 0, []string{"SENDROOM_LINK=" + strings.TrimSpace(link)}, get, output, target); done {
			room.same(path, filepath.Join(target, "large.bin"))
			check(t, os.Remove(filepath.Join(target, "large.bin")))

			downloads++
		}
	}

	room.must(link, get, output, target)
	room.same(path, filepath.Join(target, "large.bin"))

	left, err := os.ReadDir(target)
	check(t, err)

	if len(left) != 1 {
		t.Errorf("%v is left", left)
	}

	t.Logf("%d kills in each direction, %d uploads and %d downloads were done before the next one", kills, uploads, downloads)
}

// TestSurvivesAFullDisk needs an empty file system of 64 MB.
func TestSurvivesAFullDisk(t *testing.T) { //nolint:paralleltest // it measures the disk
	small := needs(t, "SENDROOM_SMALL_DISK")

	coverage.Lock()
	defer coverage.Unlock()

	room := &world{t: t, home: t.TempDir(), data: filepath.Join(small, "data")}
	room.serve()

	defer func() { room.stop() }()

	secret := strings.TrimSpace(room.must("", key, "add", "me"))
	room.must(secret, login, room.address)

	asked := objects(t, room.must("", request, "--json"))[0]
	first := room.file("first.bin", 20*megabyte)
	link := room.must("", send, first)

	done := room.run("", send, room.file("second.bin", 60*megabyte))
	if done.code != 1 {
		t.Errorf("exit code %d", done.code)
	}

	contains(t, "too large", done.stderr, "room")

	var space syscall.Statfs_t
	check(t, syscall.Statfs(small, &space))

	if used := (space.Blocks - space.Bfree) * uint64(space.Bsize); used > 24*megabyte { //nolint:gosec // it is a small number
		t.Errorf("%d bytes are used after a refusal", used)
	}

	// Something else fills the disk after the server gave the room away.
	filler := filepath.Join(small, "filler")
	third := room.file("third.bin", 30*megabyte)
	sending := room.command(nil, send, third)

	var stderr strings.Builder

	sending.Stderr = &stderr
	check(t, os.WriteFile(filler, make([]byte, 10*megabyte), 0o600))
	check(t, sending.Start())

	wait(t, "the upload to begin", func() bool {
		found, err := filepath.Glob(filepath.Join(room.data, "transfers", "*"))
		check(t, err)

		return len(found) == 2
	})

	file, err := os.OpenFile(filler, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // see above
	check(t, err)

	// Down to the last block.
	for _, portion := range []int{64 << 10, 4 << 10} {
		for err = nil; err == nil; {
			_, err = file.Write(make([]byte, portion))
		}
	}

	check(t, file.Close())
	time.Sleep(3 * time.Second)

	// Whoever wants to make room has to sign in first, and delete something.
	if status, err := room.signIn(http.DefaultClient, secret); status != http.StatusOK {
		t.Errorf("signing in on a full disk: %d %v", status, err)
	}

	room.must("", "delete", "--yes", fmt.Sprint(asked["id"]))

	target := t.TempDir()
	room.must(link, get, output, target)
	room.same(first, filepath.Join(target, "first.bin"))

	check(t, os.Remove(filler))

	if err := sending.Wait(); err != nil {
		t.Logf("%v: %s", err, stderr.String())
	}

	room.must(room.must("", send, third), get, output, target)
	room.same(third, filepath.Join(target, "third.bin"))
}

// bech32 is what age writes its keys in. It is here a second time, so that this test uses nothing of the program.
func bech32(prefix string, data []byte) string {
	const letters = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

	sum := uint32(1)
	add := func(value byte) {
		top := sum >> 25
		sum = sum&0x1ffffff<<5 ^ uint32(value)

		for bit, factor := range []uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3} {
			if top>>bit&1 == 1 {
				sum ^= factor
			}
		}
	}

	for _, letter := range []byte(prefix) {
		add(letter >> 5)
	}

	add(0)

	for _, letter := range []byte(prefix) {
		add(letter & 31)
	}

	var (
		text     strings.Builder
		rest     uint32
		restBits int
	)

	write := func(value byte) {
		add(value)
		text.WriteByte(letters[value])
	}

	text.WriteString(prefix + "1")

	for _, one := range data {
		rest, restBits = rest<<8|uint32(one), restBits+8
		for ; restBits >= 5; restBits -= 5 {
			write(byte(rest >> (restBits - 5) & 31))
		}
	}

	if restBits > 0 {
		write(byte(rest << (5 - restBits) & 31))
	}

	for range 6 {
		add(0)
	}

	sum ^= 1
	for place := range 6 {
		text.WriteByte(letters[sum>>(5*(5-place))&31])
	}

	return strings.ToUpper(text.String())
}

// TestOpensWithoutTheProgram follows docs/format.md with another implementation of age.
func TestOpensWithoutTheProgram(t *testing.T) { //nolint:paralleltest // it runs with the others here
	other := needs(t, "SENDROOM_OTHER_AGE")
	room := newWorld(t)
	room.login()

	first, second := room.file("tree/first.bin", 3*megabyte+17), room.file("tree/second.txt", 5)
	link := strings.TrimSpace(room.must("", send, filepath.Dir(first)))
	id, typed, _ := strings.Cut(link[strings.LastIndex(link, "/")+1:], "#k")

	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(typed))
	check(t, err)

	identity, err := hkdf.Key(sha256.New, secret, nil, "sendroom/v1/identity", 32)
	check(t, err)

	state := struct {
		Index int64 `json:"index"`
	}{}
	text, err := os.ReadFile(filepath.Join(room.data, "transfers", id, "state.json")) //nolint:gosec // the test made it
	check(t, err)
	check(t, json.Unmarshal(text, &state))

	sealed, err := os.ReadFile(filepath.Join(room.data, "transfers", id, "content")) //nolint:gosec // the test made it
	check(t, err)

	open := func(identity string, sealed []byte) []byte {
		directory := t.TempDir()
		check(t, os.WriteFile(filepath.Join(directory, "identity"), []byte(identity+"\n"), 0o600))

		command := exec.CommandContext(t.Context(), other, "--decrypt", "--identity", filepath.Join(directory, "identity"))
		command.Stdin, command.Stderr = bytes.NewReader(sealed), os.Stderr

		plain, err := command.Output()
		check(t, err)

		return plain
	}

	type file struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}

	var index struct {
		Identity string `json:"identity"`
		Files    []file `json:"files"`
	}

	check(t, json.Unmarshal(open(bech32("age-secret-key-pq-", identity), sealed[:state.Index]), &index))
	content := bytes.NewReader(open(index.Identity, sealed[state.Index:]))

	for number, path := range []string{first, second} {
		want, err := os.ReadFile(path) //nolint:gosec // the test made it
		check(t, err)

		got := make([]byte, index.Files[number].Size)
		_, err = io.ReadFull(content, got)
		check(t, err)

		if index.Files[number].Path != "tree/"+filepath.Base(path) || !bytes.Equal(got, want) {
			t.Errorf("%s is something else", path)
		}
	}
}

func budget[T int | time.Duration](t *testing.T, what string, got, allowed T) {
	t.Helper()
	t.Logf("%s: %v, budget %v", what, got, allowed)

	if got > allowed || got <= 0 {
		t.Errorf("%s is over the budget, or was not measured", what)
	}
}

// peak is the most memory that a process ever had, in megabytes.
func peak(t *testing.T, process int) int {
	t.Helper()

	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", process))
	if err != nil {
		t.Logf("memory: %v", err)
	}

	found := regexp.MustCompile(`VmHWM:\s+(\d+) kB`).FindStringSubmatch(string(status))
	if found == nil {
		// It has just ended.
		return 0
	}

	size, err := strconv.Atoi(found[1])
	check(t, err)

	return size >> 10
}

// timed runs a command that has to succeed. It returns what it printed, how long it took and its memory in megabytes.
func (w *world) timed(environment []string, arguments ...string) (out string, took time.Duration, memory int) {
	w.t.Helper()

	var stdout strings.Builder

	command := w.command(environment, arguments...)
	command.Stdout, command.Stderr = &stdout, os.Stderr
	began := time.Now()

	check(w.t, command.Start())

	done := make(chan error)
	go func() { done <- command.Wait() }()

	for {
		select {
		case err := <-done:
			check(w.t, err)

			return stdout.String(), time.Since(began), memory
		case <-time.After(50 * time.Millisecond):
			memory = max(memory, peak(w.t, command.Process.Pid))
		}
	}
}

// flushed is how long the disk itself takes for as much, in the same portions.
func flushed(t *testing.T, megabytes int) time.Duration {
	t.Helper()

	file, err := os.Create(filepath.Join(t.TempDir(), "flushed"))
	check(t, err)

	portion := make([]byte, 16*megabyte)
	began := time.Now()

	for range megabytes / 16 {
		_, err := file.Write(portion)
		check(t, err)
		check(t, file.Sync())
	}

	took := time.Since(began)

	check(t, errors.Join(file.Close(), os.Remove(file.Name())))

	return took
}

func TestMeetsItsBudgets(t *testing.T) { //nolint:paralleltest // it measures time
	needs(t, "SENDROOM_BUDGETS")

	const gigabytes = 2

	room := newWorld(t)
	room.login()

	path := filepath.Join(room.home, "huge.bin")
	noise := make([]byte, megabyte)

	file, err := os.Create(path) //nolint:gosec // the test made the directory
	check(t, err)

	for number := range gigabytes << 10 {
		noise[number%len(noise)]++
		_, err = file.Write(noise)
		check(t, err)
	}

	check(t, file.Close())

	t.Logf("writing 2 GB and nothing else: %.0f MB a second", gigabytes<<10/flushed(t, gigabytes<<10).Seconds())

	link, took, memory := room.timed(nil, send, path)
	t.Logf("sending 2 GB: %.0f MB a second", gigabytes<<10/took.Seconds())
	budget(t, "sending 2 GB", took, gigabytes<<10*time.Second/200)
	budget(t, "memory of the command, MB", memory, 120)

	linked := []string{"SENDROOM_LINK=" + strings.TrimSpace(link)}
	target := t.TempDir()

	_, took, memory = room.timed(linked, get, output, target)
	t.Logf("receiving 2 GB: %.0f MB a second", gigabytes<<10/took.Seconds())
	budget(t, "receiving 2 GB", took, gigabytes<<10*time.Second/200)
	budget(t, "memory of the command, MB", memory, 120)
	check(t, errors.Join(os.RemoveAll(target), os.Remove(path)))
	room.must("", "delete", "--yes", regexp.MustCompile(`/t/([a-z2-7]+)`).FindStringSubmatch(link)[1])
	budget(t, "memory of the server with one, MB", peak(t, room.server.Process.Pid), 100)

	together(t, room)
	budget(t, "memory of the server with 50 uploads and 50 downloads, MB", peak(t, room.server.Process.Pid), 100)

	starts := make([]time.Duration, 0, 20)

	for range cap(starts) {
		_, took, _ := room.timed(nil, "--version")
		starts = append(starts, took)
	}

	slices.Sort(starts)
	budget(t, "--version, median", starts[len(starts)/2], 50*time.Millisecond)
}

func together(t *testing.T, room *world) {
	t.Helper()

	path := room.file("part.bin", 30*megabyte)
	linked := []string{"SENDROOM_LINK=" + strings.TrimSpace(room.must("", send, path))}

	var work sync.WaitGroup

	for number := range 50 {
		own, target := []string{"XDG_STATE_HOME=" + t.TempDir()}, filepath.Join(room.home, "target", strconv.Itoa(number))

		for _, command := range []*exec.Cmd{room.command(own, send, path), room.command(linked, get, output, target)} {
			work.Go(func() {
				if said, err := command.CombinedOutput(); err != nil {
					t.Errorf("%v: %s", err, said)
				}
			})
		}
	}

	work.Wait()
}

func TestStartsWithManyTransfers(t *testing.T) { //nolint:paralleltest // it measures time
	needs(t, "SENDROOM_BUDGETS")

	const count = 10000

	room := newWorld(t)
	room.login()

	link := room.must("", send, room.file("small.txt", 5))
	id := regexp.MustCompile(`/t/([a-z2-7]+)`).FindStringSubmatch(link)[1]
	all := filepath.Join(room.data, "transfers")

	state, err := os.ReadFile(filepath.Join(all, id, "state.json")) //nolint:gosec // the test made it
	check(t, err)
	room.stop()

	for number := range count - 1 {
		name := strings.Map(func(digit rune) rune { return 'a' + digit - '0' }, strconv.Itoa(1000000+number))
		name += id[len(name):]
		check(t, os.Mkdir(filepath.Join(all, name), 0o700))
		check(t, os.WriteFile(filepath.Join(all, name, "state.json"), bytes.ReplaceAll(state, []byte(id), []byte(name)), 0o600)) //nolint:gosec // the test made the directory
		check(t, os.Link(filepath.Join(all, id, "content"), filepath.Join(all, name, "content")))
	}

	began := time.Now()

	room.serve()
	budget(t, "start with 10,000 transfers", time.Since(began), time.Second)

	if listed := objects(t, room.must("", list, "--json")); len(listed) != count {
		t.Errorf("%d transfers", len(listed))
	}

	t.Logf("memory %d MB", peak(t, room.server.Process.Pid))
}
