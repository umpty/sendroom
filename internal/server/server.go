// Package server puts the parts together, starts them and stops them in order.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/door"
	"github.com/umpty/sendroom/internal/site"
	"github.com/umpty/sendroom/internal/vault"
	"github.com/umpty/sendroom/internal/visitor"
)

const (
	headTime  = 10 * time.Second
	bodyTime  = 10 * time.Second
	writeTime = 60 * time.Second
	idleTime  = 60 * time.Second
	stopTime  = 8 * time.Second
	headBytes = 16 << 10
	// connections is how many there can be at once. The interface claims at most three quarters of them.
	connections = 2000
)

type server struct {
	settings *Settings
	log      *slog.Logger
	vault    *vault.Vault
	draining chan struct{}
}

// Run serves until the context ends.
func Run(ctx context.Context, settings *Settings, version string, log *slog.Logger) error {
	opened, err := vault.Open(&vault.Options{
		Directory: settings.Data, MaxStorage: settings.MaxStorage, MinFree: settings.MinFree, KeyShare: settings.KeyShare, Now: time.Now, Log: log,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", settings.Data, err)
	}

	running := &server{settings: settings, log: log, vault: opened, draining: make(chan struct{})}

	return errors.Join(running.run(ctx, version), opened.Close())
}

func (s *server) run(ctx context.Context, version string) error {
	var config net.ListenConfig

	handler, err := s.handler()
	if err != nil {
		return err
	}

	listener, err := config.Listen(ctx, "tcp", s.settings.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	s.log.Info("listening", "address", listener.Addr().String(), "data", s.settings.Data, "version", version)

	if keys, err := s.vault.Keys.List(); err == nil && len(keys) == 0 {
		s.log.Warn("nobody can send yet, make a key with: sendroom key add <name>")
	}

	return s.serve(ctx, door.Listen(listener, connections), &http.Server{
		Handler:           handler,
		ConnContext:       door.Context,
		ConnState:         door.State,
		ReadHeaderTimeout: headTime,
		IdleTimeout:       idleTime,
		MaxHeaderBytes:    headBytes,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelDebug),
	})
}

func (s *server) serve(ctx context.Context, listener net.Listener, serving *http.Server) error {
	background, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()

	var work sync.WaitGroup

	work.Go(func() { s.vault.Run(background) })

	failed := make(chan error, 1)

	work.Go(func() {
		if err := serving.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("serve: %w", err)
		}
	})

	var problem error

	select {
	case <-ctx.Done():
	case problem = <-failed:
	}

	close(s.draining)

	ending, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTime)
	defer cancel()

	// A transfer can take hours. Both sides go on when the server is back, so it is no fault to cut one.
	if err := serving.Shutdown(ending); err != nil {
		s.log.Info("transfers that were under way are cut, they go on later")

		if err := serving.Close(); err != nil {
			problem = errors.Join(problem, fmt.Errorf("stop: %w", err))
		}
	}

	stop()
	work.Wait()

	return problem
}

func (s *server) handler() (http.Handler, error) {
	interfaces := api.New(&api.Options{Vault: s.vault, Longest: s.settings.Longest, Now: time.Now, Log: s.log})

	pages, err := site.New(interfaces.SignedIn)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says that it is about the pages
	}

	mux := http.NewServeMux()
	mux.Handle("/", pages)
	mux.Handle(api.Prefix, interfaces)
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { say(writer, "ok\n") })
	mux.HandleFunc("GET /readyz", s.ready)

	return s.prompt(headers(mux)), nil
}

// prompt gives every request little time. Whatever may take longer says so when it is known who asks.
func (*server) prompt(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		door.Asks(request.Context())

		control := http.NewResponseController(writer)
		err := control.SetWriteDeadline(time.Now().Add(writeTime))

		if request.ContentLength != 0 {
			err = errors.Join(err, control.SetReadDeadline(time.Now().Add(bodyTime)))
		}

		if err != nil {
			// Nothing waits for ever, also not on a connection that takes no limit in time.
			writer.Header().Set("Connection", "close")
			writer.WriteHeader(http.StatusServiceUnavailable)

			return
		}

		next.ServeHTTP(writer, request)
	})
}

// headers are for every answer. The pages allow themselves more.
func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		header := writer.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("X-Robots-Tag", "noindex, nofollow")
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")

		if secure(request) {
			header.Set("Strict-Transport-Security", "max-age=63072000")
		}

		next.ServeHTTP(writer, request)
	})
}

// secure tells whether the visitor came over HTTPS, which only the proxy knows.
func secure(request *http.Request) bool {
	return visitor.Proxied(request) && strings.EqualFold(request.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *server) ready(writer http.ResponseWriter, _ *http.Request) {
	fail := func(text string) {
		writer.WriteHeader(http.StatusServiceUnavailable)
		say(writer, text+"\n")
	}

	select {
	case <-s.draining:
		fail("stopping")

		return
	default:
	}

	usage, err := s.vault.Usage()

	switch {
	case err != nil:
		s.log.Error("not ready", "error", err)
		fail("the disk does not answer")
	case usage.Left == 0:
		fail("the storage is full")
	default:
		say(writer, "ok\n")
	}
}

func say(writer io.Writer, text string) {
	if _, err := io.WriteString(writer, text); err != nil {
		// Whoever asked is gone, and there is nobody else to tell.
		return
	}
}
