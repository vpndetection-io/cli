package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/vpndetection-io/cli/v2/lib"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
	"golang.org/x/term"
)

// What the commands that act on an organization's account share: asking before a
// change, and saying what to do about a refusal.

// errDeclined ends a change its person did not say yes to.
var errDeclined = errors.New("nothing was changed")

// confirm asks a person before a change. With nobody to ask it refuses, saying
// what it would have done, so a script or an agent that did not mean to change
// anything has not.
func confirm(question string, yes bool) error {
	if yes {
		return nil
	}
	question = lib.Printable(question)
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return fmt.Errorf("%s\nnothing was changed: there is no terminal to ask on. Add --yes to go ahead", question)
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", question)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return errDeclined
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errDeclined
}

// everyCommand is the flags any of these commands may be given. --json is not
// here because subcommands that emit plain text alone must refuse it rather
// than break a caller piping to a JSON parser.
var everyCommand = []string{"help", "nocolor", "key", "session", "base-url", "nocache", "concurrency",
	"retries", "yes"}

// checkFlags refuses a flag the subcommand does not take, by what completion
// offers it, and one whose value is empty, as an unset shell variable leaves it.
// Ignored, either lets a change through without the limit that was typed, or
// with another key than the one meant.
func checkFlags(group, sub string) error {
	offered := completions.Sub[group].Sub[sub]
	var err error
	pflag.Visit(func(f *pflag.Flag) {
		if err != nil {
			return
		}
		if !slices.Contains(everyCommand, f.Name) && (offered == nil || !offers(offered.Flags, "--"+f.Name)) {
			err = fmt.Errorf("`%s %s %s` takes no --%s", progBase, group, sub, f.Name)
			return
		}
		// An alert's name is removed by an empty one.
		if f.Value.Type() != "bool" {
			if value := strings.TrimSpace(f.Value.String()); (value == "" || value == "[]") && (f.Name != "name" || sub != "update-alert") {
				err = fmt.Errorf("--%s is empty", f.Name)
			}
		}
	})
	return err
}

func offers(flags flagSet, name string) bool {
	_, ok := flags[name]
	return ok
}

// permission is one a key has only once a person ticks it, as the console names
// it, and who may tick it.
type permission struct {
	name string
	who  string
}

// explainAccount says what to do about a refused account call. The API answers
// with a code, and names no permission on purpose, so the caller says which one
// the call takes. hints is what else a code means there.
func explainAccount(err error, need permission, hints map[string]string) error {
	var apiErr *vpndetection.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch {
	case apiErr.StatusCode == 401:
		return fmt.Errorf("%w\nthe API key was not accepted; check `%s whoami`", err, progBase)
	case apiErr.Message == "FORBIDDEN":
		return fmt.Errorf("%w\nthis key lacks the permission '%s'. Someone who %s ticks it on the key at %s",
			err, need.name, need.who, keysURL(gConfig.ResolveBaseURL()))
	}
	if hint := hints[apiErr.Message]; hint != "" {
		err = fmt.Errorf("%w\n%s", err, strings.ReplaceAll(hint, "%s", progBase))
	}
	if apiErr.RetryAfter > 0 {
		err = fmt.Errorf("%w\ntry again in %s", err, max(apiErr.RetryAfter.Round(time.Second), time.Second))
	}
	return err
}

// keysURL is the console page where a key's permissions are ticked.
func keysURL(base string) string {
	return strings.TrimSuffix(signupURL(base), "/auth/signup") + "/api/keys"
}

// parseWhen reads a time as people type one: a day, which starts at midnight
// UTC, an instant with its offset, or a number of days from now in the
// direction given, 1 or -1.
func parseWhen(flag, text string, direction int) (time.Time, error) {
	if text == "" {
		return time.Time{}, nil
	}
	if n, err := strconv.Atoi(strings.TrimSuffix(text, "d")); err == nil && strings.HasSuffix(text, "d") && n > 0 {
		return time.Now().UTC().AddDate(0, 0, direction*n).Truncate(time.Second), nil
	}
	for _, layout := range []string{time.DateOnly, time.RFC3339} {
		if t, err := time.Parse(layout, text); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%s takes a day, as 2027-04-01, a time, as 2027-04-01T09:00:00Z, "+
		"or a number of days, as 30d; not %q", flag, text)
}
