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

func printHelpUsage() {
	fmt.Printf(
		`Usage: %[1]s usage <cmd> [<opts>] [<args>]

Description:
  What your organization has asked the API, and the emails it gets as it nears
  its quota. '%[1]s whoami' shows how much of the quota is left.

  'history' and 'top' need a key with the permission 'See usage', changing an
  alert one with 'Manage usage alerts', and 'alerts' takes either. Both are
  ticked on the key in the console, under API > Keys. No key has them otherwise.

Commands:
  history                   requests in each hour, or in each day of a period
                            longer than 14 days.
  top <what>                what your requests have most in common.
  alerts                    the alerts your organization has.
  add-alert <percent>       email everyone in your organization once usage
                            passes this share of the quota.
  update-alert <id> [<percent>]
                            change an alert's share, or its name with --name.
  delete-alert <id>         delete an alert.

What 'top' ranks:
  status, key               how the requests ended, and which key made them.
  client_ip, user_agent     where they came from, the 50 busiest.
  dataset, country, asn, company_type
                            what the addresses looked up turned out to be, up
                            to the last whole day.
  kind                      what was looked up.

Examples:
  $ %[1]s usage history --since 7d
  $ %[1]s usage history --since 2026-12-01 --until 2027-01-01 --by key
  $ %[1]s usage top country
  $ %[1]s usage add-alert 90 --name "Nearly out"

Options:
  --since <when>, --until <when>
    the period, the last 30 days unless you say: a day, as 2026-12-01, a time,
    as 2026-12-01T09:00:00Z, or a number of days ago, as 7d. A day starts at
    midnight UTC, and the one --until names is left out.
  --by <status | key>
    with 'history', a line for each status or key.
  --name <name>
    with 'add-alert' and 'update-alert', what the email calls the alert.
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

// usageRankings is what 'top' ranks by.
var usageRankings = []string{
	"status", "key", "client_ip", "user_agent", "dataset", "kind", "country", "asn", "company_type",
}

// usageOpts is what the usage commands' own flags hold.
type usageOpts struct {
	since, until string
	by           string
	name         string
	named        bool
	yes          bool
	json         bool
}

type usageCommand struct {
	usage    string
	min, max int
	need     permission
	run      func(ctx context.Context, u *vpndetection.UsageAPI, args []string, o usageOpts) error
}

var (
	seeUsage     = permission{"See usage", "manages your organization's keys"}
	manageAlerts = permission{"Manage usage alerts", "may change your organization's settings"}
)

var usageCommands = map[string]usageCommand{
	"history":      {"history", 0, 0, seeUsage, usageHistory},
	"top":          {"top <what>", 1, 1, seeUsage, usageTop},
	"alerts":       {"alerts", 0, 0, seeUsage, usageAlerts},
	"add-alert":    {"add-alert <percent>", 1, 1, manageAlerts, usageAddAlert},
	"update-alert": {"update-alert <id> [<percent>]", 1, 2, manageAlerts, usageUpdateAlert},
	"delete-alert": {"delete-alert <id>", 1, 1, manageAlerts, usageDeleteAlert},
}

var usageHints = map[string]string{
	"NOT_FOUND":           "no such alert; `%s usage alerts` shows yours",
	"LIMIT_REACHED":       "your organization has as many alerts as it may; `%s usage delete-alert <id>` makes room",
	"DUPLICATE_THRESHOLD": "there is an alert at that share already; `%s usage alerts` shows it",
}

func cmdUsage() error {
	var o usageOpts
	globalFlags()
	pflag.StringVar(&o.since, "since", "", "start of the period.")
	pflag.StringVar(&o.until, "until", "", "end of the period, itself left out.")
	pflag.StringVar(&o.by, "by", "", "a line for each status or key.")
	pflag.StringVar(&o.name, "name", "", "what the email calls the alert.")
	pflag.BoolVar(&o.yes, "yes", false, "do not ask before a change.")
	pflag.BoolVarP(&o.json, "json", "j", false, "output JSON.")
	pflag.IntVar(&fRetries, "retries", -1, "retries per request.")
	args := parseSubFlags()
	o.named = pflag.CommandLine.Changed("name")

	if fHelp || len(args) == 0 {
		printHelpUsage()
		return nil
	}
	cmd, ok := usageCommands[strings.ToLower(args[0])]
	if !ok {
		return fmt.Errorf("%q is not a usage subcommand; `%s usage --help` lists them", args[0], progBase)
	}
	args = args[1:]
	if len(args) < cmd.min || len(args) > cmd.max {
		return fmt.Errorf("usage: %s usage %s", progBase, cmd.usage)
	}
	if err := checkFlags("usage", strings.Fields(cmd.usage)[0]); err != nil {
		return err
	}

	fNoCache = true
	client, err := NewClient()
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.requireKey("a usage command"); err != nil {
		return err
	}
	return explainAccount(cmd.run(context.Background(), client.api.Usage, args, o), cmd.need, usageHints)
}

func (o usageOpts) period() (since, until time.Time, err error) {
	if since, err = parseWhen("--since", o.since, -1); err != nil {
		return
	}
	until, err = parseWhen("--until", o.until, -1)
	return
}

func usageHistory(ctx context.Context, u *vpndetection.UsageAPI, _ []string, o usageOpts) error {
	since, until, err := o.period()
	if err != nil {
		return err
	}
	if o.by != "" && o.by != "status" && o.by != "key" {
		return fmt.Errorf("--by is status or key, not %q; `%s usage top` ranks the rest", o.by, progBase)
	}
	r, err := u.Series(ctx, vpndetection.UsageQuery{Since: since, Until: until, By: o.by})
	if err != nil {
		return err
	}
	if o.json {
		return emitJSON(r)
	}
	if r.Total == 0 {
		fmt.Printf("no requests from %s to %s\n", r.Since.Format(time.RFC3339), r.Until.Format(time.RFC3339))
		return nil
	}
	layout := time.DateOnly
	if r.Grain == "hour" {
		layout = "2006-01-02 15:04"
	}
	split := o.by != ""
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	if split {
		fmt.Fprintf(w, "WHEN (UTC)\t%s\tREQUESTS\n", strings.ToUpper(o.by))
	} else {
		fmt.Fprintln(w, "WHEN (UTC)\tREQUESTS")
	}
	for _, s := range r.Series {
		for _, p := range s.Points {
			when := p.Time.UTC().Format(layout)
			if split {
				fmt.Fprintf(w, "%s\t%s\t%s\n", when, valueOf(s.Value, s.Label), humanCount(p.Count))
			} else {
				fmt.Fprintf(w, "%s\t%s\n", when, humanCount(p.Count))
			}
		}
	}
	if split {
		for _, s := range r.Series {
			fmt.Fprintf(w, "total\t%s\t%s\n", valueOf(s.Value, s.Label), humanCount(s.Total))
		}
	} else {
		fmt.Fprintf(w, "total\t%s\n", humanCount(r.Total))
	}
	return w.Flush()
}

func usageTop(ctx context.Context, u *vpndetection.UsageAPI, args []string, o usageOpts) error {
	by := strings.ReplaceAll(strings.ToLower(args[0]), "-", "_")
	if !slices.Contains(usageRankings, by) {
		return fmt.Errorf("%q is nothing to rank by; one of %s", args[0], strings.Join(usageRankings, ", "))
	}
	since, until, err := o.period()
	if err != nil {
		return err
	}
	r, err := u.Top(ctx, vpndetection.UsageTopQuery{By: by, Since: since, Until: until})
	if err != nil {
		return err
	}
	if o.json {
		return emitJSON(r)
	}
	if len(r.Rows) == 0 {
		fmt.Println("nothing to rank in that period")
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintf(w, "%s\tCOUNT\n", strings.ToUpper(by))
		for _, row := range r.Rows {
			fmt.Fprintf(w, "%s\t%s\n", valueOf(row.Value, row.Label), humanCount(row.Count))
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	if r.Through != nil {
		fmt.Fprintf(os.Stderr, "counted a whole day at a time, so far through %s\n", r.Through.Format(time.DateOnly))
	}
	return nil
}

// valueOf is a counted value with the name the API gives it, a key's or a
// network's. A client's User-Agent is whatever it sent.
func valueOf(value, label string) string {
	switch {
	case value == "" && label == "":
		return "unknown"
	case label == "" || label == value:
		return lib.Printable(value)
	case value == "":
		return lib.Printable(label)
	}
	return lib.Printable(value + " (" + label + ")")
}

func usageAlerts(ctx context.Context, u *vpndetection.UsageAPI, _ []string, o usageOpts) error {
	r, err := u.ListAlerts(ctx)
	if err != nil {
		return err
	}
	if o.json {
		return emitJSON(r)
	}
	if len(r.Alerts) == 0 {
		fmt.Printf("no alerts; `%s usage add-alert 90` adds one at 90%% of the quota\n", progBase)
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tAT\tNAME")
	for _, a := range r.Alerts {
		fmt.Fprintf(w, "%s\t%d%%\t%s\n", a.ID, a.ThresholdPct, lib.Printable(a.Name))
	}
	return w.Flush()
}

func usageAddAlert(ctx context.Context, u *vpndetection.UsageAPI, args []string, o usageOpts) error {
	percent, err := parsePercent(args[0])
	if err != nil {
		return err
	}
	if err := confirm(fmt.Sprintf("Email everyone in your organization once usage passes %d%% of the quota?",
		percent), o.yes); err != nil {
		return err
	}
	a, err := u.CreateAlert(ctx, vpndetection.UsageAlertCreateRequest{Name: o.name, ThresholdPct: percent})
	return showAlert(a, err, "added", o)
}

func usageUpdateAlert(ctx context.Context, u *vpndetection.UsageAPI, args []string, o usageOpts) error {
	var r vpndetection.UsageAlertUpdateRequest
	var changes []string
	if len(args) == 2 {
		percent, err := parsePercent(args[1])
		if err != nil {
			return err
		}
		r.ThresholdPct = percent
		changes = append(changes, fmt.Sprintf("at %d%% of the quota", percent))
	}
	if o.named {
		r.Name = &o.name
		changes = append(changes, fmt.Sprintf("named %q", o.name))
	}
	if len(changes) == 0 {
		return errors.New("nothing to change; give a percentage, or --name")
	}
	if err := confirm(fmt.Sprintf("Change alert %s: %s?", args[0], strings.Join(changes, ", ")), o.yes); err != nil {
		return err
	}
	a, err := u.UpdateAlert(ctx, args[0], r)
	return showAlert(a, err, "changed", o)
}

func showAlert(a *vpndetection.UsageAlert, err error, did string, o usageOpts) error {
	if err != nil {
		return err
	}
	if o.json {
		return emitJSON(a)
	}
	fmt.Printf("%s alert %s, at %d%% of the quota", did, a.ID, a.ThresholdPct)
	if a.Name != "" {
		fmt.Printf(", named %q", a.Name)
	}
	fmt.Println()
	return nil
}

func usageDeleteAlert(ctx context.Context, u *vpndetection.UsageAPI, args []string, o usageOpts) error {
	if err := confirm(fmt.Sprintf("Delete alert %s? Nobody gets its email again.", args[0]), o.yes); err != nil {
		return err
	}
	if err := u.DeleteAlert(ctx, args[0]); err != nil {
		return err
	}
	fmt.Printf("deleted alert %s\n", args[0])
	return nil
}

func parsePercent(text string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSuffix(text, "%"))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("a share of the quota is a whole percentage, as 90, not %q", text)
	}
	return n, nil
}
