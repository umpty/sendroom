package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/client"
	"github.com/umpty/sendroom/internal/console"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/server"
)

const (
	shortPassword = 8
	mostDownloads = 1000
	shownOthers   = 10
	folderLayout  = "2006-01-02-150405"
	shortID       = 6
)

var (
	errShort     = fmt.Errorf("a password has at least %d characters", shortPassword)
	errUnequal   = errors.New("the two passwords are not the same")
	errDownloads = fmt.Errorf("--downloads is 0 to %d", mostDownloads)
	errKind      = errors.New("this link is for something else")
	errOthers    = errors.New("cannot be sent, --skip leaves such things out")
	errArgument  = errors.New("a link is never given as an argument, because others on this machine can read those. Leave it out and paste it when asked, or pipe it in")
	errDecided   = errors.New("does not go with --to-request, whoever made the request decided it")
	errMissing   = errors.New("not everything could be opened and saved")
)

// explain says what to do about an answer of the server.
func explain(err error) error {
	switch {
	case client.Is(err, api.TypeSignIn):
		return fmt.Errorf("%w. Sign in again with: sendroom login <server>", err)
	case client.Is(err, api.TypeDenied):
		return fmt.Errorf("%w. The link is damaged", err)
	case client.Is(err, api.TypeGone):
		return fmt.Errorf("%w: it expired, was deleted, or all downloads are used", err)
	default:
		return err
	}
}

func askLink(screen *console.Console, question string, kinds ...format.Kind) (*format.Link, error) {
	text, err := screen.Line(linkVariable, question, false)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what is wrong
	}

	link, err := format.ParseLink(text)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what is wrong with the link
	}

	if slices.Contains(kinds, link.Kind) {
		return link, nil
	}

	return nil, fmt.Errorf("%w: %s", errKind, map[format.Kind]string{
		format.Transfer: "it downloads files, use: sendroom get",
		format.Request:  "it sends files, use: sendroom send --to-request <file>...",
		format.Inbox:    "it opens what was sent to a request, use: sendroom get",
	}[link.Kind])
}

// noLink catches a link among the arguments, before it is used for something else.
func noLink(check cobra.PositionalArgs) cobra.PositionalArgs {
	return usage(func(command *cobra.Command, arguments []string) error {
		for _, one := range arguments {
			if strings.HasPrefix(one, "https://") || strings.HasPrefix(one, "http://") {
				return errArgument
			}
		}

		return check(command, arguments)
	})
}

type sendOptions struct {
	expires   string
	downloads int
	password  bool
	toRequest bool
	skip      bool
	json      bool
}

func sendCommand(screen *console.Console) *cobra.Command {
	var chosen sendOptions

	command := &cobra.Command{
		Use:   "send <file or directory>...",
		Short: "Seal files, upload them and print the link",
		Long: "Seal files on this machine, upload them and print the link.\n\n" +
			"An upload that was stopped goes on where it was when the same command runs again within a day.\n" +
			"With --to-request no key is needed: the link that somebody gave you is asked for, read from the standard input, or taken from " + linkVariable + ".\n" +
			"A password is asked for, read from the standard input, or taken from " + passwordVariable + ".",
		Example: "  sendroom send film.mkv\n  sendroom send --expires 2d --downloads 1 --password report.pdf photos/",
		Args:    noLink(cobra.MinimumNArgs(1)),
		RunE: func(command *cobra.Command, arguments []string) error {
			for _, other := range []string{"expires", "downloads", "password"} {
				if chosen.toRequest && command.Flags().Changed(other) {
					return usageError{fmt.Errorf("--%s %w", other, errDecided)}
				}
			}

			return send(command.Context(), screen, &chosen, arguments)
		},
	}

	flags := command.Flags()
	flags.SortFlags = false
	flags.StringVar(&chosen.expires, "expires", "7d", "delete the files after this time, such as 12h or 30d")
	flags.IntVar(&chosen.downloads, "downloads", 0, "delete the files after so many downloads, 0 for any number")
	flags.BoolVar(&chosen.password, "password", false, "ask for a password that is needed besides the link")
	flags.BoolVar(&chosen.toRequest, "to-request", false, "send to somebody who gave you a link for it")
	flags.BoolVar(&chosen.skip, "skip", false, "leave out what is no file, such as symbolic links in a directory")
	flags.BoolVar(&chosen.json, "json", false, "print JSON: link, id, expires, size (in bytes, on the server) and files (their number)")
	flags.BoolVarP(&screen.Quiet, "quiet", "q", false, "print nothing but the link and problems")

	return command
}

func (s *sendOptions) check() (time.Duration, error) {
	keep, err := server.ParseDuration(s.expires)
	if err != nil {
		return 0, usageError{fmt.Errorf("--expires %q %w", s.expires, err)}
	}

	if s.downloads < 0 || s.downloads > mostDownloads {
		return 0, usageError{errDownloads}
	}

	return keep, nil
}

func send(ctx context.Context, screen *console.Console, chosen *sendOptions, arguments []string) error {
	keep, err := chosen.check()
	if err != nil {
		return err
	}

	found, err := gather(screen, arguments, chosen.skip)
	if err != nil {
		return err
	}

	states, err := statesDirectory()
	if err != nil {
		return err
	}

	wanted := &client.Sending{
		Files: found, Keep: keep, Downloads: chosen.downloads, States: states, Progress: screen.Begin("Sending"),
		Continued: func(done, all int64) {
			screen.Note(fmt.Sprintf("Going on where it stopped, at %s of %s", console.Size(done), console.Size(all)))
		},
	}

	connected, err := chosen.connect(ctx, screen, wanted)
	if err != nil {
		return err
	}

	screen.Advice = "The same command goes on where it stopped, within a day"

	sent, err := connected.Send(ctx, wanted)
	if err != nil {
		if errors.Is(err, client.ErrChanged) || !resumable(err) {
			screen.Advice = ""
		}

		return explain(err)
	}

	return report(screen, chosen, sent)
}

// resumable tells whether the same command can go on after an error. The server refused what is not.
func resumable(err error) bool {
	problem, refused := errors.AsType[*api.Problem](err)

	return !refused || problem.Type == api.TypeFull && problem.Received != nil || problem.Type == api.TypeBusy
}

func gather(screen *console.Console, arguments []string, skip bool) ([]client.Source, error) { //nolint:revive // it is an option
	found, err := client.Gather(arguments)
	if found == nil {
		return nil, err //nolint:wrapcheck // it names the file
	}

	for index, one := range found.Others {
		if index == shownOthers {
			screen.Say(fmt.Sprintf("and %d more", len(found.Others)-index))

			break
		}

		screen.Say(fmt.Sprintf("not sent: %q is %s", one.Place, one.Why))
	}

	if err != nil {
		return nil, err //nolint:wrapcheck // see above
	}

	if len(found.Others) > 0 && !skip {
		return nil, fmt.Errorf("%s %w", console.Count(len(found.Others), "thing", "things"), errOthers)
	}

	if len(found.Empty) > 0 {
		screen.Say("not sent: " + console.Count(len(found.Empty), "empty directory", "empty directories"))
	}

	return found.Files, nil
}

// connect finds out where to send and with which right.
func (s *sendOptions) connect(ctx context.Context, screen *console.Console, wanted *client.Sending) (*client.Client, error) {
	if !s.toRequest {
		connected, key, err := signedIn(screen)
		if err != nil {
			return nil, err
		}

		wanted.Key = key

		if s.password {
			wanted.Password, err = newPassword(screen)
		}

		return connected, err
	}

	link, err := askLink(screen, "Link of the request", format.Request)
	if err != nil {
		return nil, err
	}

	connected, err := connect(screen, link.Server)
	if err != nil {
		return nil, err
	}

	invited, err := connected.Invited(ctx, link)
	if err != nil {
		return nil, explain(err)
	}

	title := "without a title"
	if invited.Title != "" {
		title = strconv.Quote(invited.Title)
	}

	screen.Note(fmt.Sprintf("Request: %s, takes %s and %s until %s", title,
		console.Count(invited.Transfers, "upload", "uploads"), console.Size(invited.Bytes), console.When(invited.Expires)))

	wanted.Request = link

	return connected, nil
}

func newPassword(screen *console.Console) (string, error) {
	first, err := screen.Line(passwordVariable, "Password", true)
	if err != nil {
		return "", err //nolint:wrapcheck // it says what is wrong
	}

	if utf8.RuneCountInString(first) < shortPassword {
		return "", errShort
	}

	if !screen.Asked(passwordVariable) {
		return first, nil
	}

	second, err := screen.Line(passwordVariable, "Password again", true)
	if err != nil {
		return "", err //nolint:wrapcheck // it says what is wrong
	}

	if first != second {
		return "", errUnequal
	}

	return first, nil
}

func report(screen *console.Console, chosen *sendOptions, sent *client.Sent) error {
	link := ""
	if sent.Link != nil {
		link = sent.Link.String()
	}

	if chosen.json {
		return screen.JSON(struct { //nolint:wrapcheck // it says what is wrong
			Link    string    `json:"link,omitempty"`
			ID      string    `json:"id"`
			Expires time.Time `json:"expires"`
			Size    int64     `json:"size"`
			Files   int       `json:"files"`
		}{link, sent.ID, sent.Expires, sent.Size, sent.Files})
	}

	text := "Sent " + console.Count(sent.Files, "file", "files") + ", there until " + console.When(sent.Expires)
	if chosen.downloads > 0 {
		text += " or for " + console.Count(chosen.downloads, "download", "downloads")
	}

	screen.Note(text)

	if link == "" {
		return nil
	}

	return screen.Result(link) //nolint:wrapcheck // it says what is wrong
}

type getOptions struct {
	output string
	list   bool
	json   bool
}

func getCommand(screen *console.Console) *cobra.Command {
	var chosen getOptions

	command := &cobra.Command{
		Use:   "get",
		Short: "Download and open the files of a link",
		Long: "Download the files of a link and open them on this machine. No code of the server runs.\n\n" +
			"The link is asked for, read from the standard input, or taken from " + linkVariable + ".\n" +
			"A download that was stopped goes on where it was when the same command runs again.\n" +
			"The link of an inbox downloads everything that was sent to the request, each into a directory of its own.",
		Example: "  sendroom get\n  sendroom get --list\n  sendroom get --output ~/Downloads < link.txt",
		Args:    noLink(cobra.NoArgs),
		RunE: func(command *cobra.Command, _ []string) error {
			return get(command.Context(), screen, &chosen)
		},
	}

	flags := command.Flags()
	flags.SortFlags = false
	flags.StringVarP(&chosen.output, "output", "o", ".", "directory for the files")
	flags.BoolVar(&chosen.list, "list", false, "only show what there is, which does not count as a download")
	flags.BoolVar(&chosen.json, "json", false, "print one JSON object for each transfer: id, created, expires, directory and files (path, size, modified)")
	flags.BoolVarP(&screen.Quiet, "quiet", "q", false, "print nothing but problems")

	return command
}

func get(ctx context.Context, screen *console.Console, chosen *getOptions) error {
	link, err := askLink(screen, "Link", format.Transfer, format.Inbox)
	if err != nil {
		return err
	}

	connected, err := connect(screen, link.Server)
	if err != nil {
		return err
	}

	if link.Kind == format.Inbox {
		return getInbox(ctx, screen, chosen, connected, link)
	}

	password := ""

	if link.Password {
		if password, err = screen.Line(passwordVariable, "Password", true); err != nil {
			return err //nolint:wrapcheck // it says what is wrong
		}
	}

	received, err := connected.Open(ctx, link, password, client.Ticket(chosen.output, link.ID))
	if err != nil {
		return explain(err)
	}

	return save(ctx, screen, chosen, received, chosen.output)
}

func getInbox(ctx context.Context, screen *console.Console, chosen *getOptions, connected *client.Client, link *format.Link) error {
	inbox, err := connected.OpenInbox(ctx, link)
	if err != nil {
		return explain(err)
	}

	missing := len(inbox.Broken) > 0

	for _, one := range inbox.Complete {
		folder := one.Transfer.Created.Format(folderLayout) + "-" + one.Transfer.ID[:shortID]

		err := save(ctx, screen, chosen, one, filepath.Join(chosen.output, folder))
		if ctx.Err() != nil || errors.Is(err, client.ErrStalled) {
			return err
		}

		if err != nil {
			// Anybody with the link can send what this system cannot keep. It does not stand in the way of the rest.
			screen.Say(fmt.Sprintf("not saved: %s: %v", one.Transfer.ID, err))

			screen.Advice, missing = "", true
		}
	}

	if inbox.Arriving > 0 {
		screen.Say(console.Count(inbox.Arriving, "upload is", "uploads are") + " not complete yet")
	}

	if len(inbox.Complete) == 0 {
		screen.Note("Nothing else is there")
	}

	for id, err := range inbox.Broken {
		screen.Say(fmt.Sprintf("not opened: %s: %v", id, err))
	}

	if missing {
		return errMissing
	}

	return nil
}

func save(ctx context.Context, screen *console.Console, chosen *getOptions, one *client.Received, directory string) error {
	if chosen.list {
		return show(screen, chosen, one, "")
	}

	if client.Saved(directory, one) {
		if err := one.Tidy(directory); err != nil {
			return err //nolint:wrapcheck // it names the directory
		}

		screen.Note(fmt.Sprintf("Already there: %q", directory))

		return show(screen, chosen, one, directory)
	}

	screen.Advice = "The same command goes on where it stopped"

	if err := one.Save(ctx, directory, screen.Begin("Receiving")); err != nil {
		if !one.Begun(directory) {
			screen.Advice = ""
		}

		return explain(err)
	}

	screen.Advice = ""

	return show(screen, chosen, one, directory)
}

func show(screen *console.Console, chosen *getOptions, one *client.Received, directory string) error {
	if chosen.json {
		return screen.JSON(struct { //nolint:wrapcheck // it says what is wrong
			ID        string        `json:"id"`
			Created   time.Time     `json:"created"`
			Expires   time.Time     `json:"expires"`
			Directory string        `json:"directory,omitempty"`
			Files     []format.File `json:"files"`
		}{one.Transfer.ID, one.Index.Created, one.Transfer.Expires, directory, one.Index.Files})
	}

	if screen.Quiet && !chosen.list {
		return nil
	}

	for _, file := range one.Index.Files {
		name := file.Path
		if directory != "" {
			name = filepath.Join(directory, filepath.FromSlash(file.Path))
		}

		if err := screen.Result(console.Size(file.Size) + "\t" + name); err != nil {
			return err //nolint:wrapcheck // it says what is wrong
		}
	}

	return nil
}
