// Command sendroom sends large files to people, sealed before they leave the machine.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/umpty/sendroom/internal/console"
)

const (
	exitFailure = 1
	exitUsage   = 2
	exitSignal  = 128
)

const exitCodes = "Exit codes: 0 success, 1 failure, 2 wrong usage, 128 plus the number of a signal."

var errCommand = errors.New("unknown command")

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := context.WithCancelCause(context.Background())
	defer stop(nil)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	go func() {
		stop(signalError{<-signals})
		// The second one ends the program at once.
		signal.Stop(signals)
	}()

	screen := console.New()

	found, err := root(screen).ExecuteContextC(ctx)

	screen.Clear()

	if err == nil || closedPipe(err) {
		return 0
	}

	if caught, ok := errors.AsType[signalError](err); ok {
		screen.Problem(err)

		return caught.code()
	}

	screen.Problem(err)

	if _, usage := errors.AsType[usageError](err); usage {
		screen.Say("usage: " + found.UseLine())

		return exitUsage
	}

	return exitFailure
}

type signalError struct{ os.Signal }

func (s signalError) Error() string { return "stopped: " + s.String() }

func (s signalError) code() int {
	if number, ok := s.Signal.(syscall.Signal); ok {
		return exitSignal + int(number)
	}

	return exitFailure
}

type usageError struct{ error }

func (u usageError) Unwrap() error { return u.error }

func root(screen *console.Console) *cobra.Command {
	command := &cobra.Command{
		Use:           "sendroom",
		Short:         "Sends large files to people, sealed before they leave the machine, and receives them the same way",
		Example:       "  sendroom login https://send.example.org\n  sendroom send film.mkv\n  sendroom get",
		Version:       version(),
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          known,
		RunE: func(command *cobra.Command, _ []string) error {
			return command.Help()
		},
	}
	command.SuggestionsMinimumDistance = 2
	command.SetVersionTemplate("sendroom {{.Version}}\n")
	command.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	command.SetOut(os.Stdout)
	command.SetErr(os.Stderr)
	command.SetUsageTemplate(command.UsageTemplate() + "\n" + exitCodes + "\n")
	command.AddCommand(
		sendCommand(screen), getCommand(screen), requestCommand(screen), listCommand(screen), deleteCommand(screen),
		loginCommand(screen), logoutCommand(screen), serveCommand(), keyCommand(screen), healthCommand(),
	)

	return command
}

// known refuses an unknown command and names the ones that look like it.
func known(command *cobra.Command, arguments []string) error {
	if len(arguments) == 0 {
		return nil
	}

	if near := command.SuggestionsFor(arguments[0]); len(near) > 0 {
		return usageError{fmt.Errorf("%w %q, did you mean %s", errCommand, arguments[0], strings.Join(near, " or "))}
	}

	return usageError{fmt.Errorf("%w %q", errCommand, arguments[0])}
}

// usage marks a wrong number of arguments as wrong usage.
func usage(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(command *cobra.Command, arguments []string) error {
		if err := check(command, arguments); err != nil {
			return usageError{err}
		}

		return nil
	}
}

// version returns the tag the program was built from.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	return info.Main.Version
}

// closedPipe reports whether err says that the reader of the output is gone.
// On Unix the runtime ends the program with SIGPIPE before a write returns.
func closedPipe(err error) bool {
	const brokenPipe, noData = syscall.Errno(109), syscall.Errno(232)

	return runtime.GOOS == windows && (errors.Is(err, brokenPipe) || errors.Is(err, noData))
}
