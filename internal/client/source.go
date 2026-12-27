package client

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/umpty/sendroom/internal/format"
)

// The reasons not to send a file.
var (
	ErrChanged = errors.New("changed while it was being sent. Nothing of this transfer can be downloaded, send it again")
	errTwice   = errors.New("two files would have the same name")
	errNothing = errors.New("there are no files to send")
)

// Source is a file on this machine.
type Source struct {
	// Place is where it is, and Path its name in the transfer.
	Place    string    `json:"place"`
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Skipped is something in a directory that is not sent.
type Skipped struct {
	Place string
	Why   string
}

// Gathered is what the arguments of a command mean.
type Gathered struct {
	Files []Source
	// Others cannot be sent, and Empty are directories without anything in them.
	Others []Skipped
	Empty  []string
}

// Gather finds the files of the arguments. A directory is sent with all that is in it, under its own name.
func Gather(arguments []string) (*Gathered, error) {
	found := &Gathered{}

	for _, argument := range arguments {
		place, err := filepath.Abs(argument)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", argument, err)
		}

		// A link that somebody names is followed.
		info, err := os.Stat(place)
		if err != nil {
			return nil, plain(argument, err)
		}

		switch {
		case info.IsDir():
			if err := found.walk(place); err != nil {
				return nil, err
			}
		case info.Mode().IsRegular():
			found.add(place, filepath.Base(place), info)
		default:
			return nil, fmt.Errorf("%q: %w", argument, errNotFile)
		}
	}

	if len(found.Files) == 0 {
		return found, errNothing
	}

	return found, checkNames(found.Files)
}

func (g *Gathered) add(place, name string, info fs.FileInfo) {
	g.Files = append(g.Files, Source{Place: place, Path: filepath.ToSlash(name), Size: info.Size(), Modified: info.ModTime().UTC()})
}

var errNotFile = errors.New("not a file")

// plain says what is wrong with a name without repeating it unescaped.
func plain(name string, err error) error {
	if inner, ok := errors.AsType[*fs.PathError](err); ok {
		err = inner.Err
	}

	return fmt.Errorf("%q: %w", name, err)
}

func checkNames(files []Source) error {
	seen := make(map[string]string, len(files))

	for _, file := range files {
		if err := format.CheckPath(file.Path); err != nil {
			return err //nolint:wrapcheck // it names the file
		}

		if other, twice := seen[file.Path]; twice {
			return fmt.Errorf("%w: %q and %q", errTwice, other, file.Place)
		}

		seen[file.Path] = file.Place
	}

	return nil
}

func (g *Gathered) walk(root string) error {
	above := filepath.Dir(root)
	empty := map[string]bool{}

	err := filepath.WalkDir(root, func(place string, entry fs.DirEntry, err error) error {
		if err != nil {
			return plain(place, err)
		}

		delete(empty, filepath.Dir(place))

		if entry.IsDir() {
			empty[place] = true

			return nil
		}

		if !entry.Type().IsRegular() {
			g.Others = append(g.Others, Skipped{Place: place, Why: kind(entry.Type())})

			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return plain(place, err)
		}

		name, err := filepath.Rel(above, place)
		if err != nil {
			return plain(place, err)
		}

		if errors.Is(format.CheckPath(filepath.ToSlash(name)), format.ErrName) {
			g.Others = append(g.Others, Skipped{Place: place, Why: "named in a way that is not allowed"})

			return nil
		}

		g.add(place, name, info)

		return nil
	})

	g.Empty = append(g.Empty, slices.Sorted(maps.Keys(empty))...)

	return err //nolint:wrapcheck // it names the file already
}

func kind(mode fs.FileMode) string {
	if mode&fs.ModeSymlink != 0 {
		return "a symbolic link"
	}

	return "not a file"
}

// reader gives the files one after the other, and zeros up to the padded length.
type reader struct {
	files []Source
	left  int64
	open  *os.File
	rest  int64
}

func newReader(files []Source) *reader {
	var total int64
	for _, file := range files {
		total += file.Size
	}

	return &reader{files: slices.Clone(files), left: format.Padded(total)}
}

// Read fails when a file is not what it was at the start.
func (r *reader) Read(into []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}

	into = into[:min(int64(len(into)), r.left)]

	if err := r.advance(); err != nil {
		return 0, err
	}

	if r.open == nil {
		clear(into)
		r.left -= int64(len(into))

		return len(into), nil
	}

	count, err := r.open.Read(into[:min(int64(len(into)), r.rest)])
	r.rest -= int64(count)
	r.left -= int64(count)

	switch {
	case err != nil && !errors.Is(err, io.EOF):
		return count, plain(r.files[0].Place, err)
	case err != nil && r.rest > 0:
		return count, r.changed()
	case r.rest == 0:
		return count, r.end()
	default:
		return count, nil
	}
}

// advance opens the next file that has something in it.
func (r *reader) advance() error {
	for r.open == nil && len(r.files) > 0 {
		if err := r.next(); err != nil {
			return err
		}

		if r.rest == 0 {
			if err := r.end(); err != nil {
				return err
			}
		}
	}

	return nil
}

func (r *reader) changed() error { return fmt.Errorf("%q %w", r.files[0].Place, ErrChanged) }

func (r *reader) next() error {
	file, err := os.Open(r.files[0].Place)
	if err != nil {
		return plain(r.files[0].Place, err)
	}

	r.open, r.rest = file, r.files[0].Size

	return r.same()
}

// same compares an open file with what it was when the list was made.
func (r *reader) same() error {
	info, err := r.open.Stat()
	if err != nil {
		return plain(r.files[0].Place, err)
	}

	if info.Size() != r.files[0].Size || !info.ModTime().Equal(r.files[0].Modified) {
		return r.changed()
	}

	return nil
}

func (r *reader) end() error {
	err := errors.Join(r.same(), r.Close())
	r.files = r.files[1:]

	return err
}

// Close closes the file that is open, if any.
func (r *reader) Close() error {
	if r.open == nil {
		return nil
	}

	err := r.open.Close()
	r.open = nil

	if err != nil {
		return plain(r.files[0].Place, err)
	}

	return nil
}

func index(files []Source, now time.Time) (*format.Index, error) {
	list := make([]format.File, 0, len(files))
	for _, file := range files {
		list = append(list, format.File{Path: file.Path, Size: file.Size, Modified: file.Modified.Truncate(time.Second)})
	}

	return format.NewIndex(list, now) //nolint:wrapcheck // it says what is wrong with the files
}
