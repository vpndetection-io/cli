package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/pflag"
	"github.com/vpndetection-io/cli/v2/lib"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
)

func printHelpDelivery() {
	fmt.Printf(
		`Usage: %[1]s delivery <cmd> [<opts>] [<args>]

Description:
  Have each new build of a database delivered: written to storage of yours, or
  announced to a webhook.

  Every command needs a key with the permission 'Manage database delivery'.
  Someone who manages deliveries in your organization ticks it on the key in the
  console, under API > Keys. No key has it otherwise.

  A new destination is a draft, and a draft receives nothing. 'add' prints what
  to set up on your side, then 'test' checks it and 'activate' starts it.

Commands:
  list                      your destinations, and how each is doing.
  get <id>                  one destination, and what to set up on your side.
  setup <id> [<item>]       what to set up on your side, or one item of it
                            alone to write into a file.
  add <kind> <field>=<value>...
                            create a destination, as a draft.
  update <id> [<field>=<value>...]
                            change one. A new place or credential makes it a
                            draft again.
  test <id>                 write, read back and delete a small file there, or
                            send a webhook a test event.
  activate <id>             start delivering.
  pause <id>                stop until you resume it.
  resume <id>               deliver again, with what changed meanwhile.
  send <id>                 deliver what changed right now.
  history [<id>]            deliveries and failures of the last 90 days.
  events <id>               a webhook's events, with your endpoint's answers.
  resend <id> <event>       send one of those events again.
  secret <id>               the secret a webhook's events are signed with, by
                            the Standard Webhooks spec
                            (https://docs.vpndetection.io/integrations/webhooks).
  delete <id>               delete a destination. Delivered files stay.

Kinds, and the fields of each (a field in brackets can be left out):
  webhook         url
  s3              bucket region roleArn [prefix]
  s3_compatible   endpoint bucket accessKeyId [region] [prefix] [pathStyle]
  gcs             bucket [prefix]
  azure_blob      [prefix]
  sftp            host username [port] [path] [auth=<key | password>]
  ftps            host username [port] [path] [tls=<explicit | implicit>]
                  [skipCertVerify]

Examples:
  # Amazon S3, by a role. It can be named before it exists: 'add' prints the
  # policies to create it with.
  $ %[1]s delivery add s3 bucket=acme-data region=us-east-1 prefix=ip \
      roleArn=arn:aws:iam::123456789012:role/vpndetection --database ip_company_v1
  $ %[1]s delivery setup <id> trust_policy > trust-policy.json
  $ %[1]s delivery test <id>
  $ %[1]s delivery activate <id>

  # A webhook, told about two databases.
  $ %[1]s delivery add webhook url=https://example.com/hook --database vpn_ip_v1,ip_company_v1

  # Storage with a credential, read from a file.
  $ %[1]s delivery add azure_blob --secret-file sas-url.txt --database ip_company_v1:mmdb

Options:
  --database <id>[:<format>]
    a database to deliver, as csvgz unless you name a format. Repeat it, or
    separate several with commas. With 'update' it replaces the selection.
  --name <name>
    a label of your own.
  --mode <mirror | archive>
    mirror overwrites each file with the new build. (default) archive writes
    each build to a dated folder.
  --retention-days <n | all>
    how many days archive keeps a build.
  --secret-file <path>
    the file holding the credential, '-' for standard input: the secret access
    key of s3_compatible, the container SAS URL of azure_blob, the password of
    ftps and sftp. 'add' reads it from VPNDETECTION_DELIVERY_SECRET too, and
    asks for it without either.
  --new-host-key
    with 'update', forget an sftp server's key, after you replaced it.
  --full
    with 'send', deliver every file again, at most once an hour.
  --rotate
    with 'secret', replace it. The old one verifies for another 24 hours.
  --page <n>, --limit <n>
    which page of 'history', and how many rows of it or of 'events' to show.
  --yes
    do not ask before a change. Without a terminal to ask on, a command that
    changes something says what it would do and stops.
  --json, -j
    output the API's answer as JSON.
  --retries <n>
    retries per request that only reads. One that changes something is sent once.
  --help, -h
    show help.
`, progBase)
}

// deliveryOpts is what the delivery commands' own flags hold.
type deliveryOpts struct {
	databases  []string
	name       string
	mode       string
	retention  string
	secretFile string
	newHostKey bool
	full       bool
	rotate     bool
	page       int
	limit      int
	yes        bool
	json       bool
}

func cmdDelivery() error {
	var o deliveryOpts
	globalFlags()
	lookupFlags()
	pflag.StringSliceVar(&o.databases, "database", nil, "a database to deliver, <id>[:<format>].")
	pflag.StringVar(&o.name, "name", "", "a label of your own.")
	pflag.StringVar(&o.mode, "mode", "", "mirror or archive.")
	pflag.StringVar(&o.retention, "retention-days", "", "how many days archive keeps a build, or all.")
	pflag.StringVar(&o.secretFile, "secret-file", "", "the file holding the credential, - for standard input.")
	pflag.BoolVar(&o.newHostKey, "new-host-key", false, "forget an sftp server's key.")
	pflag.BoolVar(&o.full, "full", false, "deliver every file again.")
	pflag.BoolVar(&o.rotate, "rotate", false, "replace the signing secret.")
	pflag.IntVar(&o.page, "page", 0, "which page of the history.")
	pflag.IntVar(&o.limit, "limit", 0, "how many rows to show.")
	pflag.BoolVar(&o.yes, "yes", false, "do not ask before a change.")
	pflag.BoolVarP(&o.json, "json", "j", false, "output JSON.")
	args := parseSubFlags()

	if fHelp || len(args) == 0 {
		printHelpDelivery()
		return nil
	}
	cmd, ok := deliveryCommands[strings.ToLower(args[0])]
	if !ok {
		return fmt.Errorf("%q is not a delivery subcommand; `%s delivery --help` lists them", args[0], progBase)
	}
	args = args[1:]
	if len(args) < cmd.min || len(args) > cmd.max {
		return fmt.Errorf("usage: %s delivery %s", progBase, cmd.usage)
	}
	if err := checkFlags("delivery", strings.Fields(cmd.usage)[0]); err != nil {
		return err
	}

	fNoCache = true
	client, err := NewClient()
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.requireKey("a delivery command"); err != nil {
		return err
	}
	err = cmd.run(context.Background(), client.api.Delivery, args, o)
	return explainAccount(err, deliveryPermission, deliveryHints)
}

type deliveryCommand struct {
	usage    string
	min, max int
	run      func(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error
}

const manyFields = 32

var deliveryCommands = map[string]deliveryCommand{
	"list":     {"list", 0, 0, deliveryList},
	"ls":       {"list", 0, 0, deliveryList},
	"get":      {"get <id>", 1, 1, deliveryGet},
	"setup":    {"setup <id> [<item>]", 1, 2, deliverySetup},
	"add":      {"add <kind> <field>=<value>...", 1, manyFields, deliveryAdd},
	"update":   {"update <id> [<field>=<value>...]", 1, manyFields, deliveryUpdate},
	"test":     {"test <id>", 1, 1, deliveryTest},
	"activate": {"activate <id>", 1, 1, deliveryActivate},
	"pause":    {"pause <id>", 1, 1, deliveryPause},
	"resume":   {"resume <id>", 1, 1, deliveryResume},
	"send":     {"send <id> [--full]", 1, 1, deliverySend},
	"history":  {"history [<id>]", 0, 1, deliveryHistory},
	"events":   {"events <id>", 1, 1, deliveryEvents},
	"resend":   {"resend <id> <event>", 2, 2, deliveryResend},
	"secret":   {"secret <id> [--rotate]", 1, 1, deliverySecret},
	"delete":   {"delete <id>", 1, 1, deliveryDelete},
	"rm":       {"delete <id>", 1, 1, deliveryDelete},
}

func deliveryList(ctx context.Context, d *vpndetection.DeliveryAPI, _ []string, o deliveryOpts) error {
	list, err := d.List(ctx)
	if err != nil {
		return err
	}
	if o.json {
		return emitJSON(list)
	}
	if len(list.Destinations) == 0 {
		fmt.Printf("no destinations; `%s delivery add` creates one\n", progBase)
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tKIND\tSTATE\tTO\tLAST DELIVERED\tERROR")
	for _, x := range list.Destinations {
		last, failure := "", ""
		if x.LastSuccess != nil {
			last = x.LastSuccess.Format(time.RFC3339)
		}
		if x.FailingSince != nil && x.LastError != nil {
			failure, _, _ = strings.Cut(*x.LastError, ":")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			x.ID, lib.Printable(x.Name), x.Kind, stateOf(x), lib.Printable(x.Target), last, failure)
	}
	return w.Flush()
}

func deliveryGet(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	return showDestination(o, "")(d.Get(ctx, args[0]))
}

// showDestination prints a call's destination under what the call did.
func showDestination(o deliveryOpts, did string) func(*vpndetection.DeliveryDestinationResult, error) error {
	return func(r *vpndetection.DeliveryDestinationResult, err error) error {
		if err != nil {
			return err
		}
		if o.json {
			return emitJSON(r)
		}
		if did != "" {
			fmt.Printf("%s\n\n", did)
		}
		printDestination(r)
		return nil
	}
}

func deliverySetup(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	r, err := d.Get(ctx, args[0])
	if err != nil {
		return err
	}
	if len(args) == 1 {
		if o.json {
			return emitJSON(r.Setup)
		}
		switch setup := setupText(r); {
		case setup != "":
			fmt.Print(setup)
		case hasPendingSetup(r):
			if next := nextCommand(r.Destination); next != "" {
				fmt.Printf("setup is not ready yet. Next:\n  $ %s delivery %s\n", progBase, next)
			} else {
				fmt.Println("setup is not available for this destination yet")
			}
		default:
			fmt.Println("nothing to set up on your side for this destination")
		}
		return nil
	}
	value, ok := r.Setup[args[1]]
	if !ok || value == nil {
		items := setupItems(r.Setup)
		if len(items) == 0 {
			return fmt.Errorf("a %s destination has no %q to set up", r.Destination.Kind, args[1])
		}
		return fmt.Errorf("a %s destination has no %q to set up; it has: %s",
			r.Destination.Kind, args[1], strings.Join(items, ", "))
	}
	if o.json {
		return emitJSON(value)
	}
	switch v := value.(type) {
	case string:
		fmt.Println(v)
	case map[string]any:
		// The file's contents, which are compared as they are, so no newline.
		if contents, ok := v["contents"].(string); ok {
			fmt.Print(contents)
			return nil
		}
		return emitJSON(v)
	default:
		return emitJSON(v)
	}
	return nil
}

func deliveryAdd(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	kind, err := parseKind(args[0])
	if err != nil {
		return err
	}
	r, err := deliveryRequest(kind, args[1:], o)
	if err != nil {
		return err
	}
	if r.Name == "" {
		r.Name = kind.title
	}
	if missing := kind.missing(r.Config); len(missing) > 0 {
		return fmt.Errorf("%s needs %s", kind.id, strings.Join(missing, ", "))
	}
	if err := kind.takeSecret(&r, o, true); err != nil {
		return err
	}
	if err := confirm(fmt.Sprintf("Add %q (%s) as a draft: %s?",
		r.Name, kind.id, strings.Join(changesOf(args[1:], r, o), ", ")), o.yes); err != nil {
		return err
	}
	return showDestination(o, fmt.Sprintf("added %q, a draft: nothing is delivered until you activate it",
		lib.Printable(r.Name)))(
		d.Create(ctx, vpndetection.DeliveryCreateRequest{
			Kind: kind.id, Name: r.Name, Config: r.Config, Secret: r.Secret, SASURL: r.SASURL,
			Mode: r.Mode, RetentionDays: r.RetentionDays, Files: r.Files,
		}))
}

func deliveryUpdate(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	now, err := d.Get(ctx, args[0])
	if err != nil {
		return err
	}
	kind, err := parseKind(now.Destination.Kind)
	if err != nil {
		return err
	}
	r, err := deliveryRequest(kind, args[1:], o)
	if err != nil {
		return err
	}
	if err := kind.takeSecret(&r, o, false); err != nil {
		return err
	}
	if len(r.Config) > 0 {
		// The API takes a config as the whole of it, so what was not named keeps its value.
		config := map[string]any{}
		for name, value := range now.Destination.Config {
			config[name] = value
		}
		for name, value := range r.Config {
			config[name] = value
		}
		r.Config = config
	} else {
		r.Config = nil
	}
	changes := changesOf(args[1:], r, o)
	if len(changes) == 0 {
		return errors.New("nothing to change; name a field, as prefix=ip, or an option, as --database")
	}
	if err := confirm(fmt.Sprintf("Change %q (%s): %s?", now.Destination.Name, now.Destination.Target,
		strings.Join(changes, ", ")), o.yes); err != nil {
		return err
	}
	return showDestination(o, fmt.Sprintf("changed %q", lib.Printable(now.Destination.Name)))(d.Update(ctx, args[0], r))
}

// deliveryRequest is what the fields and options of an add or an update ask for.
func deliveryRequest(kind deliveryKind, fields []string, o deliveryOpts) (vpndetection.DeliveryUpdateRequest, error) {
	r := vpndetection.DeliveryUpdateRequest{Name: o.name, Mode: o.mode, ResetHostKey: o.newHostKey}
	var err error
	if r.Config, r.Secret, err = kind.parse(fields); err != nil {
		return r, err
	}
	for _, name := range o.databases {
		id, format, _ := strings.Cut(name, ":")
		if format == "" {
			format = string(vpndetection.FormatCSVGZ)
		}
		r.Files = append(r.Files, vpndetection.DeliveryFileChoice{DatasetID: id, Format: format})
	}
	if o.retention != "" {
		r.RetentionDays = vpndetection.Null[int]()
		if o.retention != "all" {
			n, err := strconv.Atoi(o.retention)
			if err != nil || n < 1 {
				return r, fmt.Errorf("--retention-days is a number of days or all, not %q", o.retention)
			}
			r.RetentionDays = vpndetection.Set(n)
		}
	}
	return r, nil
}

// errTestFailed ends a test that printed which step failed.
var errTestFailed = errors.New("the test did not pass")

func deliveryTest(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	if !o.json {
		fmt.Fprintln(os.Stderr, "testing; a server that is slow to answer can take 90 seconds...")
	}
	r, err := d.Test(ctx, args[0])
	if err != nil {
		return err
	}
	if o.json {
		if err := emitJSON(r); err != nil {
			return err
		}
	} else {
		next := ""
		if r.OK {
			// Ask for the destination's updated state so a draft with no
			// databases or an already-active destination gets the right step.
			if dest, err := d.Get(ctx, args[0]); err == nil {
				next = nextCommand(dest.Destination)
			}
		}
		printTest(r, args[0], next)
	}
	if !r.OK {
		return errTestFailed
	}
	return nil
}

func deliveryActivate(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	return changeState(ctx, d, args[0], o,
		"Start delivering %s to %q (%s)? The current build of each goes out in about a minute.",
		"%q is active: the current builds go out in about a minute, and each new one after it", d.Activate)
}

func deliveryPause(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	return changeState(ctx, d, args[0], o, "Stop delivering %s to %q (%s)?", "%q is paused", d.Pause)
}

func deliveryResume(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	return changeState(ctx, d, args[0], o, "Deliver %s to %q (%s) again, with what changed meanwhile?",
		"%q is active again", d.Resume)
}

func changeState(
	ctx context.Context, d *vpndetection.DeliveryAPI, id string, o deliveryOpts, ask, did string,
	call func(context.Context, string) (*vpndetection.DeliveryDestinationResult, error),
) error {
	now, err := askAbout(ctx, d, id, o, func(x vpndetection.DeliveryDestination) string {
		return fmt.Sprintf(ask, deliveredFiles(x.Files), x.Name, x.Target)
	})
	if err != nil {
		return err
	}
	return showDestination(o, fmt.Sprintf(did, lib.Printable(now.Name)))(call(ctx, id))
}

// askAbout confirms a change to a destination, which question describes.
func askAbout(
	ctx context.Context, d *vpndetection.DeliveryAPI, id string, o deliveryOpts,
	question func(vpndetection.DeliveryDestination) string,
) (*vpndetection.DeliveryDestination, error) {
	r, err := d.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &r.Destination, confirm(question(r.Destination), o.yes)
}

func deliverySend(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	what := "the files that changed"
	if o.full {
		what = "every file again"
	}
	if _, err := askAbout(ctx, d, args[0], o, func(x vpndetection.DeliveryDestination) string {
		return fmt.Sprintf("Deliver %s to %q (%s) now?", what, x.Name, x.Target)
	}); err != nil {
		return err
	}
	r, err := d.DeliverNow(ctx, args[0], vpndetection.DeliverNowOptions{Full: o.full})
	if err != nil {
		return err
	}
	switch {
	case o.json:
		return emitJSON(r)
	case r.Due == nil:
		fmt.Println("the delivery is queued")
	case *r.Due == 0:
		fmt.Println("nothing to deliver: every file is already there")
	default:
		fmt.Printf("%s going out within about a minute; `%s delivery history %s` follows it\n",
			plural(*r.Due, "file"), progBase, args[0])
	}
	return nil
}

func deliveryHistory(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	query := vpndetection.DeliveryHistoryQuery{Page: o.page, PageSize: o.limit}
	if len(args) == 1 {
		query.DestinationID = args[0]
	}
	h, err := d.History(ctx, query)
	if err != nil {
		return err
	}
	if o.json {
		return emitJSON(h)
	}
	if len(h.Attempts) == 0 {
		fmt.Println("no deliveries recorded")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "WHEN\tDESTINATION\tDATABASE\tFORMAT\tOUTCOME\tWHY\tSIZE\tERROR")
	for _, a := range h.Attempts {
		size := ""
		if a.Bytes != nil {
			size = humanBytes(*a.Bytes)
		}
		failure := deref(a.ErrorCode)
		if text := deref(a.Error); text != "" {
			failure = strings.TrimSpace(failure + " " + lib.Printable(text))
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.Created.Format(time.RFC3339),
			lib.Printable(a.DestinationName), deref(a.DatasetID), deref(a.Format), a.Outcome, a.Trigger, size, failure)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if h.Total > len(h.Attempts) {
		fmt.Fprintf(os.Stderr, "%d of %d; --page and --limit show others\n", len(h.Attempts), h.Total)
	}
	return nil
}

func deliveryEvents(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	r, err := d.WebhookAttempts(ctx, args[0], vpndetection.WebhookAttemptsQuery{Limit: o.limit})
	if err != nil {
		return err
	}
	if o.json {
		return emitJSON(r)
	}
	if len(r.Attempts) == 0 {
		fmt.Println("no events sent")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "WHEN\tEVENT\tTYPE\tDATABASE\tOUTCOME\tHTTP\tANSWER")
	outcomes := []string{"ok", "pending", "failed", "sending"}
	for _, a := range r.Attempts {
		outcome := strconv.Itoa(a.Status)
		if a.Status >= 0 && a.Status < len(outcomes) {
			outcome = outcomes[a.Status]
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", a.Created.Format(time.RFC3339), a.MsgID,
			deref(a.EventType), deref(a.Dataset), outcome, a.StatusCode, shortened(lib.Printable(a.Response), 60))
	}
	return w.Flush()
}

func deliveryResend(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	if _, err := askAbout(ctx, d, args[0], o, func(x vpndetection.DeliveryDestination) string {
		return fmt.Sprintf("Send %s to %q (%s) again?", args[1], x.Name, x.Target)
	}); err != nil {
		return err
	}
	if err := d.ResendWebhook(ctx, args[0], args[1]); err != nil {
		return err
	}
	fmt.Printf("sent again; `%s delivery events %s` shows the answer\n", progBase, args[0])
	return nil
}

func deliverySecret(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	secret := ""
	var err error
	if o.rotate {
		if _, err := askAbout(ctx, d, args[0], o, func(x vpndetection.DeliveryDestination) string {
			return fmt.Sprintf("Replace the signing secret of %q (%s)? The old one verifies for another 24 hours.",
				x.Name, x.Target)
		}); err != nil {
			return err
		}
		if secret, err = d.RotateSecret(ctx, args[0]); err != nil {
			return err
		}
	}
	if secret == "" {
		if secret, err = d.Secret(ctx, args[0]); err != nil {
			if o.rotate {
				return fmt.Errorf("%w\nthe secret was replaced, but could not be read back: `%s delivery secret %s` "+
					"prints it, without --rotate", err, progBase, args[0])
			}
			return err
		}
	}
	if o.json {
		return emitJSON(map[string]string{"secret": secret})
	}
	fmt.Println(secret)
	return nil
}

func deliveryDelete(ctx context.Context, d *vpndetection.DeliveryAPI, args []string, o deliveryOpts) error {
	x, err := askAbout(ctx, d, args[0], o, func(x vpndetection.DeliveryDestination) string {
		return fmt.Sprintf("Delete %q (%s)? Nothing more is delivered to it. Files already there stay.",
			x.Name, x.Target)
	})
	if err != nil {
		return err
	}
	if err := d.Delete(ctx, args[0]); err != nil {
		return err
	}
	fmt.Printf("deleted %q\n", lib.Printable(x.Name))
	return nil
}

var deliveryPermission = permission{"Manage database delivery", "manages deliveries in your organization"}

var deliveryHints = map[string]string{
	"NOT_FOUND":      "no such destination; `%s delivery list` shows yours",
	"LIMIT_REACHED":  "your organization has as many destinations of this kind as it may; `%s delivery list` shows them",
	"NOT_VERIFIED":   "it needs databases and a passing test first: `%s delivery update` with --database, then `test`",
	"NOT_CONFIGURED": "this webhook has no url yet; `%s delivery update <id> url=<url>` sets it",
	"PAUSED_BY_US":   "VPNDetection paused this destination: write to support@vpndetection.io",
	"WRONG_KIND":     "that is for another kind of destination; `%s delivery get <id>` names this one's",
	"WRONG_STATE":    "its state does not allow that; `%s delivery get <id>` shows it and the next step",
}

// setupItems is the names of what setup holds, sorted.
func setupItems(setup map[string]any) []string {
	var items []string
	for name, value := range setup {
		if value != nil {
			items = append(items, name)
		}
	}
	slices.Sort(items)
	return items
}
