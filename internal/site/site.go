// Package site serves the pages. They are built from web/ and part of the program.
package site

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	directory  = "files"
	assets     = "/assets/"
	downloader = "download.js"
	page       = ".html"
	hashLength = 16
	missing    = "missing"

	// policy is for every page. The pages say the same and more, but these two only work in a header.
	policy = "frame-ancestors 'none'; object-src 'none'"
	// work is for scripts, because one that runs as a worker has a policy of its own.
	work   = "default-src 'none'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'"
	rights = "camera=(), geolocation=(), microphone=(), payment=(), usb=()"
)

//go:embed files
var built embed.FS

// file is a file that is ready to be sent.
type file struct {
	kind string
	// tag is different for every content, because two pages share an address.
	tag    string
	plain  []byte
	packed []byte
}

// Site serves the pages and what belongs to them.
type Site struct {
	files map[string]*file
	// version is in the address of every script and style, so a browser can keep them for ever.
	version  string
	signedIn func(*http.Request) bool
}

// New reads the pages. The function tells whether somebody is signed in.
func New(signedIn func(*http.Request) bool) (*Site, error) {
	site := &Site{files: map[string]*file{}, signedIn: signedIn}
	contents := map[string][]byte{}
	sum := sha256.New()

	err := fs.WalkDir(built, directory, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		content, err := built.ReadFile(name)
		contents[path.Base(name)] = content

		return errors.Join(err, write(sum, content))
	})
	if err != nil {
		return nil, fmt.Errorf("pages: %w", err)
	}

	site.version = hex.EncodeToString(sum.Sum(nil))[:hashLength]

	for name, content := range contents {
		if path.Ext(name) == page {
			content = bytes.ReplaceAll(content, []byte(`"`+assets), []byte(`"`+assets+site.version+"/"))
		}

		ready, err := prepare(name, content)
		if err != nil {
			return nil, err
		}

		site.files[name] = ready
	}

	return site, nil
}

func write(to io.Writer, content []byte) error {
	_, err := to.Write(content)

	return err //nolint:wrapcheck // a hash never fails
}

func prepare(name string, content []byte) (*file, error) {
	kinds := map[string]string{
		page: "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
		".svg": "image/svg+xml", ".md": "text/plain; charset=utf-8",
	}

	var packed bytes.Buffer

	packer := gzip.NewWriter(&packed)
	if err := errors.Join(write(packer, content), packer.Close()); err != nil {
		return nil, fmt.Errorf("pages: %w", err)
	}

	sum := sha256.Sum256(content)

	return &file{kind: kinds[path.Ext(name)], tag: hex.EncodeToString(sum[:hashLength]), plain: content, packed: packed.Bytes()}, nil
}

// ServeHTTP answers GET and HEAD.
func (s *Site) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.Header().Set("Allow", "GET, HEAD")
		writer.WriteHeader(http.StatusMethodNotAllowed)

		return
	}

	address := request.URL.Path

	if rest, found := strings.CutPrefix(address, assets); found {
		s.asset(writer, request, rest)

		return
	}

	switch address {
	case "/" + downloader, "/licenses.md":
		// A worker belongs to its address, so this one cannot have a version in it.
		s.send(writer, request, strings.TrimPrefix(address, "/"), "no-cache", http.StatusOK)
	default:
		s.page(writer, request)
	}
}

func (s *Site) asset(writer http.ResponseWriter, request *http.Request, rest string) {
	version, name, _ := strings.Cut(rest, "/")
	if version != s.version || s.files[name] == nil || path.Ext(name) == page {
		// A page of an older version is still open. It gets no files of this one.
		s.send(writer, request, missing+page, "no-store", http.StatusNotFound)

		return
	}

	s.send(writer, request, name, "public, max-age=31536000, immutable", http.StatusOK)
}

func (s *Site) page(writer http.ResponseWriter, request *http.Request) {
	name, status := s.choose(request)
	if name == "" {
		http.Redirect(writer, request, "/", http.StatusSeeOther)

		return
	}

	header := writer.Header()
	header.Set("Content-Security-Policy", policy)
	header.Set("Permissions-Policy", rights)
	header.Set("Cross-Origin-Opener-Policy", "same-origin")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	s.send(writer, request, name+page, "private, no-cache", status)
}

// choose finds the page of an address, or nothing when somebody has to sign in first. What is wrong with a link is said
// by its page, because only the browser knows all of it.
func (s *Site) choose(request *http.Request) (name string, status int) {
	switch request.URL.Path {
	case "/":
		if s.signedIn(request) {
			return "send", http.StatusOK
		}

		return "signin", http.StatusOK
	case "/sent", "/requests":
		if s.signedIn(request) {
			return strings.TrimPrefix(request.URL.Path, "/"), http.StatusOK
		}

		return "", http.StatusSeeOther
	default:
	}

	kind, id, _ := strings.Cut(strings.TrimPrefix(request.URL.Path, "/"), "/")
	links := map[string]string{"t": "transfer", "r": "request", "i": "inbox"}

	if found := links[strings.ToLower(kind)]; found != "" && id != "" && !strings.Contains(id, "/") {
		return found, http.StatusOK
	}

	return missing, http.StatusNotFound
}

func (s *Site) send(writer http.ResponseWriter, request *http.Request, name, keep string, status int) {
	found := s.files[name]
	content, tag := found.plain, `"`+found.tag+`"`
	header := writer.Header()
	header.Set("Content-Type", found.kind)
	header.Set("Cache-Control", keep)
	header.Add("Vary", "Accept-Encoding")

	if path.Ext(name) == ".js" {
		header.Set("Content-Security-Policy", work)
	}

	if strings.Contains(request.Header.Get("Accept-Encoding"), "gzip") {
		content, tag = found.packed, `"`+found.tag+`-gzip"`

		header.Set("Content-Encoding", "gzip")
	}

	if status != http.StatusOK {
		writer.WriteHeader(status)

		if request.Method == http.MethodGet {
			if write(writer, content) != nil {
				return
			}
		}

		return
	}

	header.Set("ETag", tag)
	http.ServeContent(writer, request, name, time.Time{}, bytes.NewReader(content))
}
