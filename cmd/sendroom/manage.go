package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/client"
	"github.com/umpty/sendroom/internal/console"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/server"
)

const (
	mostUploads = 1000
	requestKind = "request"
	// leastRoom is more than one small file takes when it is sealed.
	leastRoom = 1 << 20
)

var (
	errUploads = fmt.Errorf("--uploads is 1 to %d", mostUploads)
	errRoom    = errors.New("--size is at least 1M")
	errNoID    = errors.New("is not the name of a transfer or a request, see: sendroom list")
)

func requestCommand(screen *console.Console) *cobra.Command {
	var (
		expires, limit string
		wanted         client.NewRequest
		asJSON         bool
	)

	command := &cobra.Command{
		Use:   requestKind,
		Short: "Make a link with which somebody without a key can send you files",
		Long: "Make a link with which somebody without a key can send you files, and one that opens what was sent.\n\n" +
			"The first link is to give away. The second one is yours: keep it, nobody can make it again, also not the server.",
		Example: "  sendroom request --title 'Photos of the trip' --expires 14d",
		Args:    usage(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			keep, err := server.ParseDuration(expires)
			if err != nil {
				return usageError{fmt.Errorf("--expires %q %w", expires, err)}
			}

			bytes, err := server.ParseSize(limit)
			if err != nil {
				return usageError{fmt.Errorf("--size %q %w", limit, err)}
			}

			if bytes < leastRoom {
				return usageError{errRoom}
			}

			if wanted.Transfers < 1 || wanted.Transfers > mostUploads {
				return usageError{errUploads}
			}

			wanted.Keep, wanted.Bytes = keep, bytes

			connected, key, err := signedIn(screen)
			if err != nil {
				return err
			}

			give, own, err := connected.Request(command.Context(), key, &wanted)
			if err != nil {
				return explain(err)
			}

			if asJSON {
				return screen.JSON(struct {
					ID    string `json:"id"`
					Send  string `json:"send"`
					Inbox string `json:"inbox"`
				}{give.ID, give.String(), own.String()})
			}

			return screen.Result("Give away: "+give.String(), "Keep:      "+own.String())
		},
	}

	flags := command.Flags()
	flags.SortFlags = false
	flags.StringVar(&wanted.Title, "title", "", "what you ask for. Whoever has the link reads it, the server cannot")
	flags.StringVar(&expires, "expires", "7d", "how long the link takes files, and how long each upload stays after it arrived")
	flags.StringVar(&limit, "size", "10G", "how much can be there at a time")
	flags.IntVar(&wanted.Transfers, "uploads", 10, "how many uploads can be there at a time") //nolint:mnd // a default
	flags.BoolVar(&asJSON, "json", false, "print JSON: id, send and inbox (the two links)")

	return command
}

// listed is one line of a list.
type listed struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Request  string    `json:"request,omitempty"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires"`
	Size     int64     `json:"size"`
	Received int64     `json:"received"`
	Limit    int       `json:"limit"`
	Used     int       `json:"used"`
}

func listCommand(screen *console.Console) *cobra.Command {
	var asJSON bool

	command := &cobra.Command{
		Use:   "list",
		Short: "Show what you sent and asked for",
		Long:  "Show what you sent and asked for. The server knows no names of files, so there are none.",
		Args:  usage(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			all, err := owned(command.Context(), screen)
			if err != nil {
				return err
			}

			if len(all) == 0 {
				screen.Note("Nothing is there")
			}

			for index := range all {
				if asJSON {
					err = screen.JSON(&all[index])
				} else {
					err = screen.Result(all[index].String())
				}

				if err != nil {
					return err //nolint:wrapcheck // it says what is wrong
				}
			}

			return nil
		},
	}
	command.Flags().BoolVar(&asJSON, "json", false,
		"print one JSON object for each: id, kind (transfer, upload or request), request, created, expires, size, received, limit and used")

	return command
}

func owned(ctx context.Context, screen *console.Console) ([]listed, error) {
	connected, key, err := signedIn(screen)
	if err != nil {
		return nil, err
	}

	requests, err := connected.Requests(ctx, key)
	if err != nil {
		return nil, explain(err)
	}

	transfers, err := connected.Transfers(ctx, key)
	if err != nil {
		return nil, explain(err)
	}

	all := make([]listed, 0, len(requests)+len(transfers))
	for _, one := range requests {
		all = append(all, listed{ID: one.ID, Kind: requestKind, Created: one.Created, Expires: one.Expires, Size: one.Bytes, Limit: one.Transfers})
	}

	for index := range transfers {
		all = append(all, listTransfer(&transfers[index]))
	}

	return all, nil
}

func listTransfer(one *api.Transfer) listed {
	kind := "transfer"
	if !one.Complete() {
		kind = "upload"
	}

	return listed{
		ID: one.ID, Kind: kind, Request: one.Request, Created: one.Created, Expires: one.Expires,
		Size: one.Size, Received: one.Received, Limit: one.Limit, Used: one.Used,
	}
}

// String is a line for people.
func (l *listed) String() string {
	state := console.Count(l.Used, "download", "downloads")

	switch {
	case l.Kind == requestKind:
		state = fmt.Sprintf("takes %d uploads", l.Limit)
	case l.Kind == "upload":
		state = fmt.Sprintf("%d%% arrived", l.Received*100/max(l.Size, 1))
	case l.Request != "":
		state = "for " + l.Request
	case l.Limit > 0:
		state = fmt.Sprintf("%d of %d downloads", l.Used, l.Limit)
	}

	return strings.Join([]string{l.ID, l.Kind, console.When(l.Created), "until " + console.When(l.Expires), console.Size(l.Size), state}, "\t")
}

func deleteCommand(screen *console.Console) *cobra.Command {
	var yes bool

	command := &cobra.Command{
		Use:     "delete <id>...",
		Short:   "Delete transfers and requests from the server, by the names that list shows",
		Example: "  sendroom list\n  sendroom delete abcdefghijklmnopqrstuvwxya",
		Args:    noLink(cobra.MinimumNArgs(1)),
		RunE: func(command *cobra.Command, arguments []string) error {
			for _, id := range arguments {
				if !format.ValidID(id) {
					return usageError{fmt.Errorf("%q %w", id, errNoID)}
				}
			}

			connected, key, err := signedIn(screen)
			if err != nil {
				return err
			}

			if !yes {
				if err := screen.Confirm("Delete " + strings.Join(arguments, ", ") + " from " + connected.Server() + "?"); errors.Is(err, console.ErrNobody) {
					return usageError{err}
				} else if err != nil {
					return err //nolint:wrapcheck // it says that nothing was done
				}
			}

			var problems []error

			for _, id := range arguments {
				if err := connected.Delete(command.Context(), key, id); err != nil {
					problems = append(problems, fmt.Errorf("%s: %w", id, err))
				}
			}

			return errors.Join(problems...)
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "do not ask")

	return command
}
