package server

import (
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	day         = 24 * time.Hour
	longestDays = 3650
	kibi        = 1 << 10
	program     = "sendroom"
	windows     = "windows"
	mac         = "darwin"
)

// The reasons to refuse a setting.
var (
	ErrSize     = errors.New("needs a size such as 500M, 25G or 2T")
	ErrDuration = errors.New("needs a time such as 12h or 30d")
	ErrRange    = errors.New("is out of range")
	errPercent  = errors.New("is 1 to 100")
	errListen   = errors.New("needs a host and a port, such as 127.0.0.1:8080 or :8080")
	errNoHome   = errors.New("no directory for data is known, set SENDROOM_DATA")
)

// Setting is one thing that can be configured, as an option or in the environment.
type Setting struct {
	Option   string
	Variable string
	Default  string
	Help     string
}

// SettingList lists the settings of the server.
func SettingList() []Setting {
	return []Setting{
		{"listen", "SENDROOM_LISTEN", "127.0.0.1:8080", "address and port to listen on"},
		{"data", "SENDROOM_DATA", "", "directory of the data (default " + dataHelp() + ")"},
		{"max-expiry", "SENDROOM_MAX_EXPIRY", "30d", "longest time that files can be kept"},
		{"max-storage", "SENDROOM_MAX_STORAGE", "0", "most room for all files together, 0 for no limit but the disk"},
		{"min-free", "SENDROOM_MIN_FREE", "1G", "take no files when the disk would have less free than this"},
		{"key-share", "SENDROOM_KEY_SHARE", "50", "most of all room that the files of one key can take when there are more keys, in percent"},
	}
}

func dataHelp() string {
	switch runtime.GOOS {
	case windows:
		return `%LOCALAPPDATA%\sendroom`
	case mac:
		return "~/Library/Application Support/sendroom"
	default:
		return "~/.local/share/sendroom"
	}
}

// Settings are the checked settings of the server.
type Settings struct {
	Listen     string
	Data       string
	Longest    time.Duration
	MaxStorage int64
	MinFree    int64
	KeyShare   int64
}

// Parse checks the settings. The function gives the text of a setting by the name of its option.
func Parse(text func(option string) string) (*Settings, error) {
	settings := &Settings{Listen: text("listen")}

	var problems []error

	check := func(option string, err error) {
		if err != nil {
			problems = append(problems, fmt.Errorf("--%s %q %w", option, text(option), err))
		}
	}

	var err error

	check("listen", checkListen(settings.Listen))

	settings.Data, err = DataDirectory(text("data"))
	check("data", err)

	settings.Longest, err = ParseDuration(text("max-expiry"))
	check("max-expiry", err)

	settings.MaxStorage, err = ParseSize(text("max-storage"))
	check("max-storage", err)

	settings.MinFree, err = ParseSize(text("min-free"))
	check("min-free", err)

	settings.KeyShare, err = parsePercent(text("key-share"))
	check("key-share", err)

	return settings, errors.Join(problems...)
}

// DataDirectory returns the directory of the data, or the usual place on this system when the text is empty.
func DataDirectory(text string) (string, error) {
	if text != "" {
		return text, nil
	}

	if directory := os.Getenv("XDG_DATA_HOME"); directory != "" && runtime.GOOS != windows {
		return filepath.Join(directory, program), nil
	}

	if directory := os.Getenv("LOCALAPPDATA"); directory != "" && runtime.GOOS == windows {
		return filepath.Join(directory, program), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", errNoHome
	}

	if runtime.GOOS == mac {
		return filepath.Join(home, "Library", "Application Support", program), nil
	}

	return filepath.Join(home, ".local", "share", program), nil
}

func parsePercent(text string) (int64, error) {
	number, err := strconv.ParseInt(strings.TrimSuffix(text, "%"), 10, 64)
	if err != nil || number < 1 || number > 100 {
		return 0, errPercent
	}

	return number, nil
}

func checkListen(address string) error {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return errListen
	}

	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 && port != "0" {
		return errListen
	}

	return nil
}

// ParseSize reads a number of bytes such as 25G.
func ParseSize(text string) (int64, error) {
	units := map[string]int64{"": 1, "K": kibi, "M": kibi * kibi, "G": kibi * kibi * kibi, "T": kibi * kibi * kibi * kibi}
	digits := strings.TrimRight(text, "KMGTkmgt")

	unit, found := units[strings.ToUpper(text[len(digits):])]
	if !found {
		return 0, ErrSize
	}

	number, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, ErrSize
	}

	if number < 0 || number > math.MaxInt64/unit {
		return 0, ErrRange
	}

	return number * unit, nil
}

// ParseDuration reads a time such as 12h or 30d.
func ParseDuration(text string) (time.Duration, error) {
	if number, found := strings.CutSuffix(text, "d"); found {
		days, err := strconv.Atoi(number)
		if err != nil {
			return 0, ErrDuration
		}

		if days < 1 || days > longestDays {
			return 0, ErrRange
		}

		return time.Duration(days) * day, nil
	}

	duration, err := time.ParseDuration(text)
	if err != nil {
		return 0, ErrDuration
	}

	if duration < time.Minute || duration > longestDays*day {
		return 0, ErrRange
	}

	return duration, nil
}
