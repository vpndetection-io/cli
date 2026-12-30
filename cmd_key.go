package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/pflag"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
)

func printHelpKey() {
	fmt.Printf(
		`Usage: %[1]s key <cmd> [<opts>]

Description:
  Make an API key that may do less than the one in use, as one for a server or
  for a test, or replace or end the one in use.

  Every command needs a key with the permission 'Make narrower keys'. Someone
  who manages your organization's keys ticks it on the key in the console,
  under API > Keys. No key has it otherwise.

  A new key's secret is printed, so whatever keeps this output, as a CI log or
  an AI agent's transcript, keeps the key too. --key-file writes it to a file
  that only your account can open instead.

Commands:
  add       make a key. It may do no more than the key in use, from no more
            addresses, and for no longer.
  rotate    give the key in use a new secret. The old one stops working within
            seconds, everywhere. A session stored here gets the new one.
  revoke    end the key in use, for good. The keys it made go on working.

Examples:
  $ %[1]s key add --name web --scope ip.lookup --from 203.0.113.0/24 --key-file web.key
  $ %[1]s key add --name nightly --scope db.download --expires 90d
  $ %[1]s key rotate

Options:
  --name <name>
    with 'add', what to call the key.
  --scope <scope>
    with 'add', what it may do: ip.lookup looks addresses up, db.download
    downloads databases. Repeat it, or separate the two with a comma.
  --from <address or CIDR>
    with 'add', where it may be used from. Repeat it, or separate several with
    commas. Without it, wherever the key in use may.
  --expires <when>
    with 'add', when it stops working: a day, as 2027-04-01, a time, as
    2027-04-01T09:00:00Z, or a number of days, as 90d. Without it, when the key
    in use does.
  --key-file <path>
    write the secret to this new file and do not print it.
  --yes
    do not ask before a change. Without a terminal to ask on, a command says
    what it would do and stops.
  --json, -j
    output the API's answer as JSON.
  --help, -h
    show help.
`, progBase)
}

// keyOpts is what the key commands' own flags hold.
type keyOpts struct {
	name    string
	scopes  []string
	from    []string
	expires string
	file    string
	yes     bool
	json    bool
}

var makeKeys = permission{"Make narrower keys", "manages your organization's keys"}

var keyHints = map[string]string{
	"EXCEEDS_KEY":   "a new key may do no more than the one making it, from no more addresses and for no longer",
	"LIMIT_REACHED": "your organization's keys have made as many others as they may; revoke some in the console",
}

func cmdKey() error {
	var o keyOpts
	globalFlags()
	lookupFlags()
	pflag.StringVar(&o.name, "name", "", "what to call the key.")
	pflag.StringSliceVar(&o.scopes, "scope", nil, "what the key may do.")
	pflag.StringSliceVar(&o.from, "from", nil, "where the key may be used from.")
	pflag.StringVar(&o.expires, "expires", "", "when the key stops working.")
	pflag.StringVar(&o.file, "key-file", "", "write the secret to this new file.")
	pflag.BoolVar(&o.yes, "yes", false, "do not ask before a change.")
	pflag.BoolVarP(&o.json, "json", "j", false, "output JSON.")
	args := parseSubFlags()

	if fHelp || len(args) == 0 {
		printHelpKey()
		return nil
	}
	var run func(context.Context, *Client, keyOpts) error
	switch strings.ToLower(args[0]) {
	case "add":
		run = keyAdd
	case "rotate":
		run = keyRotate
	case "revoke":
		run = keyRevoke
	default:
		return fmt.Errorf("%q is not a key subcommand; `%s key --help` lists them", args[0], progBase)
	}
	if len(args) > 1 {
		return fmt.Errorf("`%s key %s` takes no argument, and got %q", progBase, args[0], args[1])
	}
	if err := checkFlags("key", strings.ToLower(args[0])); err != nil {
		return err
	}

	fNoCache = true
	client, err := NewClient()
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.requireKey("a key command"); err != nil {
		return err
	}
	return explainAccount(run(context.Background(), client, o), makeKeys, keyHints)
}

func keyAdd(ctx context.Context, c *Client, o keyOpts) error {
	if o.name == "" || len(o.scopes) == 0 {
		return errors.New("a new key needs --name and --scope, as --name web --scope ip.lookup")
	}
	expires, err := parseWhen("--expires", o.expires, 1)
	if err != nil {
		return err
	}
	r := vpndetection.APIKeyCreateRequest{Name: o.name, AllowedScopes: o.scopes, AllowedCIDRs: o.from}
	about := "may " + strings.Join(o.scopes, ", ")
	if len(o.from) > 0 {
		about += ", from " + strings.Join(o.from, ", ")
	}
	if !expires.IsZero() {
		r.Expires = vpndetection.Set(expires)
		about += ", until " + expires.Format(time.RFC3339)
	}
	if err := confirm(fmt.Sprintf("Make an API key %q that %s?", o.name, about), o.yes); err != nil {
		return err
	}
	made, err := withKeyFile(o, func() (*vpndetection.CreatedAPIKey, error) { return c.api.APIKeys.Create(ctx, r) })
	if err != nil || o.json {
		return err
	}
	fmt.Fprintf(os.Stderr, "made key %q, ID %s; it can take half a minute to work everywhere\n", o.name, made.ID)
	return nil
}

func keyRotate(ctx context.Context, c *Client, o keyOpts) error {
	if err := confirm(fmt.Sprintf("Give the key %s a new secret? The old one stops working within seconds, "+
		"everywhere it is used.", maskKey(c.key)), o.yes); err != nil {
		return err
	}
	made, err := withKeyFile(o, func() (*vpndetection.CreatedAPIKey, error) { return c.api.APIKeys.RotateSelf(ctx) })
	if made == nil {
		var apiErr *vpndetection.Error
		if errors.As(err, &apiErr) && (apiErr.Kind == vpndetection.KindNetwork || apiErr.Kind == vpndetection.KindServerError) {
			return fmt.Errorf("%w\nthe key may have been replaced all the same: if the old one no longer works, "+
				"read the new one at %s", err, keysURL(gConfig.ResolveBaseURL()))
		}
		return err
	}
	stored, saveErr := replaceStoredKey(c.key, made.Key)
	if _, source := gConfig.ResolveKey(); saveErr != nil && !strings.HasPrefix(source, "session ") {
		// The key came from outside, so the settings need not hold it, and a script reading the new one
		// must not take this for a rotation that failed.
		held := "any session stored here that holds the old secret still does"
		if len(stored) > 0 {
			held = "session " + strings.Join(stored, ", ") + " still holds the old secret"
		}
		fmt.Fprintf(os.Stderr, "warn: the settings here could not be changed, so %s: %v\n", held, saveErr)
	} else if saveErr != nil {
		return errors.Join(err, fmt.Errorf(
			"the key was replaced, but not in the settings here: %w\n`%s login --paste` stores the new one", saveErr, progBase))
	}
	if saveErr == nil && len(stored) > 0 {
		fmt.Fprintf(os.Stderr, "the new secret is stored in session %s\n", strings.Join(stored, ", "))
	}
	fmt.Fprintln(os.Stderr, "the old secret stops working within seconds: put the new one wherever it is used")
	return err
}

func keyRevoke(ctx context.Context, c *Client, o keyOpts) error {
	if err := confirm(fmt.Sprintf("End the key %s for good? Whatever uses it stops working.", maskKey(c.key)),
		o.yes); err != nil {
		return err
	}
	if err := c.api.APIKeys.RevokeSelf(ctx); err != nil {
		return err
	}
	fmt.Printf("revoked %s\n", maskKey(c.key))
	if _, source := gConfig.ResolveKey(); strings.HasPrefix(source, "session ") {
		fmt.Fprintf(os.Stderr, "%s still holds it; `%s session rm %s` forgets it\n",
			source, progBase, strings.TrimPrefix(source, "session "))
	}
	return nil
}

// withKeyFile makes a key and hands its secret over: to --key-file, opened
// before the request, since a secret that then has nowhere to go is lost with
// the old one already dead, or to standard output. It returns the key whenever
// one was made.
func withKeyFile(o keyOpts, make func() (*vpndetection.CreatedAPIKey, error)) (*vpndetection.CreatedAPIKey, error) {
	var file *os.File
	if o.file != "" {
		var err error
		if file, err = createPrivate(o.file); err != nil {
			return nil, err
		}
	}
	made, err := make()
	if err != nil {
		if file != nil {
			_ = file.Close()
			_ = os.Remove(o.file)
		}
		return nil, err
	}
	var writeErr error
	if file != nil {
		_, writeErr = fmt.Fprintln(file, made.Key)
		if err := file.Close(); writeErr == nil {
			writeErr = err
		}
	}
	inFile := file != nil && writeErr == nil
	if o.json {
		err = emitKey(made, inFile)
	} else if !inFile {
		_, err = fmt.Println(made.Key)
	}
	if inFile {
		fmt.Fprintf(os.Stderr, "the secret is in %s\n", o.file)
	}
	if writeErr != nil {
		err = errors.Join(err, fmt.Errorf("the secret could not be written to the file, so it was printed: %w", writeErr))
	}
	return made, err
}

// emitKey prints the API's answer, without the secret where a file holds it.
func emitKey(made *vpndetection.CreatedAPIKey, inFile bool) error {
	if !inFile {
		return emitJSON(made)
	}
	body, err := json.Marshal(made)
	if err != nil {
		return err
	}
	var members map[string]any
	if err := json.Unmarshal(body, &members); err != nil {
		return err
	}
	delete(members, "key")
	return emitJSON(members)
}

// replaceStoredKey puts a rotated key's new secret into every session that holds
// the old one, and names them. It reads the file as it is now, as touchSession
// does, so what another terminal stored meanwhile survives.
func replaceStoredKey(old, secret string) ([]string, error) {
	path, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	cfg, err := readConfig(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var stored []string
	for _, name := range cfg.SessionNames() {
		if s := cfg.Sessions[name]; s.Key == old {
			s.Key = secret
			stored = append(stored, name)
		}
	}
	if len(stored) == 0 {
		return nil, nil
	}
	return stored, SaveConfig(cfg)
}
