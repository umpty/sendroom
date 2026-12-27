package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/umpty/sendroom/internal/server"
)

const (
	healthTime = 5 * time.Second
	longAnswer = 4096
)

var errHealth = errors.New("the server is not ready")

func now() time.Time { return time.Now() }

func serveCommand() *cobra.Command {
	command := &cobra.Command{
		Use:     "serve",
		Short:   "Run the server",
		Example: "  sendroom serve\n  sendroom serve --listen :8080 --max-storage 500G",
		Args:    usage(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			settings, err := server.Parse(settingsOf(command, server.SettingList()))
			if err != nil {
				return usageError{err}
			}

			log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
			warnUnknown(log)

			return server.Run(command.Context(), settings, version(), log)
		},
	}

	var variables strings.Builder

	for _, setting := range server.SettingList() {
		command.Flags().String(setting.Option, setting.Default, setting.Help)

		_, _ = fmt.Fprintf(&variables, "  %-22s --%s\n", setting.Variable, setting.Option)
	}

	command.Flags().SortFlags = false
	command.Long = command.Short + ".\n\nEvery option can also be set in the environment. An option wins.\n\n" + variables.String()

	return command
}

// settingsOf reads a setting from the options, then from the environment, then takes the default.
func settingsOf(command *cobra.Command, settings []server.Setting) func(option string) string {
	return func(option string) string {
		flag := command.Flags().Lookup(option)
		if flag.Changed {
			return flag.Value.String()
		}

		for _, setting := range settings {
			if text := os.Getenv(setting.Variable); setting.Option == option && text != "" {
				return text
			}
		}

		return flag.DefValue
	}
}

// warnUnknown finds misspelled variables, which would otherwise do nothing without a word.
func warnUnknown(log *slog.Logger) {
	known := map[string]bool{serverVariable: true, keyVariable: true, linkVariable: true, passwordVariable: true, insecureVariable: true}
	for _, setting := range server.SettingList() {
		known[setting.Variable] = true
	}

	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "SENDROOM_") && !known[name] {
			log.Warn("an unknown setting is ignored", "variable", name)
		}
	}
}

func dataDirectory(option string) (string, error) {
	if option == "" {
		option = os.Getenv("SENDROOM_DATA")
	}

	return server.DataDirectory(option) //nolint:wrapcheck // it says what to do
}

func healthCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "health",
		Short: "Ask the server on this machine whether it is ready, for the health check of a container",
		Args:  usage(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			listen := os.Getenv("SENDROOM_LISTEN")
			if listen == "" {
				listen = server.SettingList()[0].Default
			}

			host, port, err := net.SplitHostPort(listen)
			if err != nil {
				return usageError{fmt.Errorf("SENDROOM_LISTEN: %w", err)}
			}

			if address := net.ParseIP(host); host == "" || address != nil && address.IsUnspecified() {
				host = "127.0.0.1"
			}

			request, err := http.NewRequestWithContext(command.Context(), http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", http.NoBody) //nolint:gosec // it asks where the server listens
			if err != nil {
				return fmt.Errorf("health: %w", err)
			}

			response, err := (&http.Client{Timeout: healthTime}).Do(request) //nolint:gosec // see above
			if err != nil {
				return fmt.Errorf("health: %w", err)
			}

			text, err := io.ReadAll(io.LimitReader(response.Body, longAnswer))
			if err = errors.Join(err, response.Body.Close()); err != nil {
				return fmt.Errorf("health: %w", err)
			}

			if response.StatusCode != http.StatusOK {
				return fmt.Errorf("%w: %s", errHealth, strings.TrimSpace(string(text)))
			}

			return nil
		},
	}
}
