package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/client"
	"github.com/umpty/sendroom/internal/console"
	"github.com/umpty/sendroom/internal/disk"
	"github.com/umpty/sendroom/internal/vault"
)

const (
	serverVariable   = "SENDROOM_SERVER"
	keyVariable      = "SENDROOM_KEY"
	linkVariable     = "SENDROOM_LINK"
	passwordVariable = "SENDROOM_PASSWORD"
	insecureVariable = "SENDROOM_INSECURE_HTTP"
	program          = "sendroom"
	windows          = "windows"
)

var (
	errNoServer = errors.New("no server is known yet, start with: sendroom login https://send.example.org")
	errNoPlace  = errors.New("no directory for settings is known, set " + serverVariable + " and " + keyVariable)
	errBool     = errors.New("needs true or false")
	errUnknown  = errors.New("the server does not know this key")
)

// account is where somebody sends his files, and with which key.
type account struct {
	Server string `json:"server"`
	Key    string `json:"key"`
}

// place returns a directory for settings or for state, by the rules of the system.
func place(variable, unix, mac string) (string, error) {
	if directory := os.Getenv(variable); directory != "" && runtime.GOOS != windows {
		return filepath.Join(directory, program), nil
	}

	if directory := os.Getenv("LOCALAPPDATA"); directory != "" && runtime.GOOS == windows {
		return filepath.Join(directory, program, filepath.Base(unix)), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", errNoPlace
	}

	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", program, mac), nil
	}

	return filepath.Join(home, filepath.FromSlash(unix), program), nil
}

func accountFile() (string, error) {
	directory, err := place("XDG_CONFIG_HOME", ".config", "settings")

	return filepath.Join(directory, "account.json"), err
}

func statesDirectory() (string, error) {
	directory, err := place("XDG_STATE_HOME", ".local/state", "state")

	return filepath.Join(directory, "uploads"), err
}

// options are for every client.
func options(screen *console.Console) (*client.Options, error) {
	insecure := false

	if text := os.Getenv(insecureVariable); text != "" {
		value, err := strconv.ParseBool(text)
		if err != nil {
			return nil, usageError{fmt.Errorf("%s %w", insecureVariable, errBool)}
		}

		insecure = value
	}

	return &client.Options{Insecure: insecure, Retry: screen.Retry, Patience: client.Patience}, nil
}

func connect(screen *console.Console, server string) (*client.Client, error) {
	chosen, err := options(screen)
	if err != nil {
		return nil, err
	}

	connected, err := client.New(server, chosen)
	if errors.Is(err, client.ErrServer) {
		return nil, usageError{fmt.Errorf("%q %w", server, err)}
	}

	return connected, err //nolint:wrapcheck // it says what to do
}

// signedIn returns the server and the key that are used, from the environment or from the last login.
func signedIn(screen *console.Console) (*client.Client, string, error) {
	saved, err := savedAccount()
	if err != nil {
		return nil, "", err
	}

	server := cmp.Or(os.Getenv(serverVariable), saved.Server)

	if server == "" {
		return nil, "", errNoServer
	}

	connected, err := connect(screen, server)
	if err != nil {
		return nil, "", err
	}

	key := os.Getenv(keyVariable)
	if key == "" && connected.Server() == saved.Server {
		// A key belongs to one server and is never shown to another one.
		key = saved.Key
	}

	if key == "" {
		return nil, "", fmt.Errorf("there is no key for %s, start with: sendroom login %s", connected.Server(), connected.Server()) //nolint:err113 // it holds the address
	}

	return connected, key, nil
}

func savedAccount() (*account, error) {
	saved := &account{}

	if os.Getenv(serverVariable) != "" && os.Getenv(keyVariable) != "" {
		return saved, nil
	}

	file, err := accountFile()
	if err != nil {
		return nil, err
	}

	if err := disk.ReadJSON(file, saved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err //nolint:wrapcheck // it names the file
	}

	return saved, nil
}

func loginCommand(screen *console.Console) *cobra.Command {
	return &cobra.Command{
		Use:   "login <server>",
		Short: "Remember a server and your key for it",
		Long: "Remember a server and your key for it. The key is asked for, read from the standard input, or taken from " + keyVariable + ".\n" +
			"It is stored in a file that only you can read.",
		Example: "  sendroom login https://send.example.org",
		Args:    usage(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, arguments []string) error {
			connected, err := connect(screen, arguments[0])
			if err != nil {
				return err
			}

			key, err := screen.Line(keyVariable, "Key", true)
			if err != nil {
				return err //nolint:wrapcheck // it says what is wrong
			}

			key = strings.TrimSpace(key)

			found, err := connected.Account(command.Context(), key)
			if client.Is(err, api.TypeSignIn) {
				return fmt.Errorf("%s: %w", connected.Server(), errUnknown)
			}

			if err != nil {
				return explain(err)
			}

			file, err := accountFile()
			if err != nil {
				return err
			}

			if err := os.MkdirAll(filepath.Dir(file), disk.PrivateRoom); err != nil {
				return fmt.Errorf("settings: %w", err)
			}

			if err := disk.WriteJSON(file, &account{connected.Server(), key}); err != nil {
				return err //nolint:wrapcheck // it names the file
			}

			screen.Note(fmt.Sprintf("Signed in at %s as %s", connected.Server(), found.Name))

			return nil
		},
	}
}

func logoutCommand(screen *console.Console) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Forget the server and the key",
		Args:  usage(cobra.NoArgs),
		RunE: func(*cobra.Command, []string) error {
			file, err := accountFile()
			if err != nil {
				return err
			}

			if err := os.Remove(file); errors.Is(err, os.ErrNotExist) {
				screen.Note("There was nothing to forget")
			} else if err != nil {
				return fmt.Errorf("settings: %w", err)
			}

			return nil
		},
	}
}

func keyCommand(screen *console.Console) *cobra.Command {
	command := &cobra.Command{
		Use:   "key",
		Short: "Decide who can send with a server, on the machine where it runs",
		Args:  usage(cobra.NoArgs),
		RunE:  func(command *cobra.Command, _ []string) error { return command.Help() },
	}

	var data string

	command.PersistentFlags().StringVar(&data, "data", "", "directory of the data, as for serve ($SENDROOM_DATA)")
	command.AddCommand(
		&cobra.Command{
			Use:     "add <name>",
			Short:   "Make a key and show it once",
			Example: "  sendroom key add anna",
			Args:    usage(cobra.ExactArgs(1)),
			RunE: func(_ *cobra.Command, arguments []string) error {
				keys, err := openKeys(data)
				if err != nil {
					return err
				}

				text, err := keys.Add(arguments[0])
				if err != nil {
					return err //nolint:wrapcheck // it says what is wrong
				}

				return screen.Result(text)
			},
		},
		&cobra.Command{
			Use:   "list",
			Short: "Show the names of the keys",
			Args:  usage(cobra.NoArgs),
			RunE: func(*cobra.Command, []string) error {
				keys, err := openKeys(data)
				if err != nil {
					return err
				}

				all, err := keys.List()
				if err != nil {
					return err //nolint:wrapcheck // it names the file
				}

				for _, one := range all {
					if err := screen.Result(one.Name + "\t" + console.When(one.Created)); err != nil {
						return err //nolint:wrapcheck // it says what is wrong
					}
				}

				return nil
			},
		},
		&cobra.Command{
			Use:   "remove <name>",
			Short: "Take a key away. Its requests take nothing any more, what was sent stays until it expires",
			Args:  usage(cobra.ExactArgs(1)),
			RunE: func(_ *cobra.Command, arguments []string) error {
				keys, err := openKeys(data)
				if err != nil {
					return err
				}

				return keys.Remove(arguments[0])
			},
		},
	)

	return command
}

func openKeys(data string) (*vault.Keys, error) {
	directory, err := dataDirectory(data)
	if err != nil {
		return nil, err
	}

	keys, err := vault.OpenKeys(directory, now)

	return keys, err //nolint:wrapcheck // it names the file
}
