package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	vpndetection "github.com/vpndetection-io/sdk-go/v6"

	"github.com/vpndetection-io/cli/v2/lib"
)

func printHelpWhoami() {
	fmt.Printf(
		`Usage: %[1]s whoami [<opts>]

Aliases: entitlement

Description:
  Which credential this machine uses, the plan behind it, and how much of its
  quota has been used.

  Usage counts from the anniversary of your subscription, or of your
  organization's creation on the free plan, not the calendar month and not the
  billing period, and it is the same number a lookup is gated on. It can lag a
  few seconds behind what you have just sent. Past the quota a lookup is
  refused until the quota resets, unless overage is turned on in Billing.

Examples:
  $ %[1]s whoami
  $ %[1]s entitlement --json
  $ %[1]s --session work whoami

Options:
  --json, -j
    output JSON instead of the readable block.
  --help, -h
    show help.
`, progBase)
}

func cmdWhoami() error {
	globalFlags()
	lookupFlags()
	resolve := formatFlags()
	parseSubFlags()

	if fHelp {
		printHelpWhoami()
		return nil
	}
	opts, err := resolve()
	if err != nil {
		return err
	}

	if err := gConfig.checkNamedSession(); err != nil {
		return err
	}
	key, source := gConfig.ResolveKey()
	api := gConfig.ResolveBaseURL()
	if api == "" {
		api = vpndetection.DefaultBaseURL
	}

	machine := opts.format == lib.FormatJSON || opts.format == lib.FormatJSONL
	if key == "" {
		if machine {
			// Standard output is the JSON a script parses, so the notice is an
			// error: on stdout with a 0 it reads as an answer.
			return fmt.Errorf("not authenticated; run `%s login`, or set VPNDETECTION_API_KEY", progBase)
		}
		fmt.Println("not authenticated")
		fmt.Printf("\nRun `%s login` to use a key, or `%s signup` to create a free account.\n", progBase, progBase)
		fmt.Println("A free key answers VPN, Tor, relay, anycast, location, asn and hostname on its")
		fmt.Println("organization's quota. A paid plan answers more fields, at the volume you need:")
		fmt.Println("https://vpndetection.io/pricing")
		return nil
	}

	client, err := NewClient()
	if err != nil {
		return err
	}
	defer client.Close()

	acct, err := client.api.MyEntitlement(context.Background())
	if err != nil {
		return explain(err)
	}

	if machine {
		return emitJSON(acct)
	}

	// The credential first, because "which key am I even using" is the question
	// that brings most people here.
	fmt.Printf("key          %s\n", maskKey(key))
	fmt.Printf("from         %s\n", source)
	if name := gConfig.ActiveSessionName(); name != "" && gConfig.Sessions[name] != nil {
		fmt.Printf("session      %s\n", name)
	}
	fmt.Printf("api          %s\n", withoutLogin(api))
	fmt.Printf("org          %s\n", acct.OrgID)
	if len(acct.Apikey.AllowedCidrs) > 0 {
		fmt.Printf("allowed from %s\n", strings.Join(acct.Apikey.AllowedCidrs, ", "))
	}
	if acct.Apikey.Expires != nil {
		fmt.Printf("expires      %s\n", acct.Apikey.Expires.Format(time.RFC3339))
	}

	// The plan's name as the API serves it, never one built from its key: a plan can be renamed.
	fmt.Printf("\nplan         %s\n", acct.Plan.Name)
	fmt.Printf("fields       %s tier\n", acct.Plan.Tier)

	fmt.Printf("\nused         %s of %s\n",
		humanCount(acct.Usage.Requests), quotaText(acct.Usage.Quota))
	if acct.Usage.Quota > 0 {
		fmt.Printf("             %s\n", usageBar(acct.Usage.Requests, acct.Usage.Quota))
	}
	// The hard limit is the quota while overage is off, the default and the free plan's only
	// state, or the overage cap set in Billing; null means overage with no cap, which is NOT zero.
	// Past a hard limit the API refuses a lookup, a 429 without Retry-After, until usage resets.
	switch limit := acct.Usage.HardLimit; {
	case limit == nil:
		fmt.Printf("overage      lookups past the quota are billed as overage, with no overage cap set\n")
	case *limit > acct.Usage.Quota:
		fmt.Printf("overage cap  %s; lookups past the quota are billed as overage\n", humanCount(*limit))
		fmt.Printf("past it      a lookup is refused, and exits 1, until the quota resets\n")
	default:
		fmt.Printf("past it      a lookup is refused, and exits 1, until the quota resets\n")
	}
	fmt.Printf("resets       %s (%s)\n",
		acct.Usage.WindowEnd.Format(time.RFC3339), until(acct.Usage.WindowEnd))
	return nil
}

// usageBar draws consumption as a proportion, which is the thing a person
// actually reads off this command.
func usageBar(used, quota int64) string {
	const width = 40
	pct := float64(used) / float64(quota)
	if pct > 1 {
		pct = 1
	}
	filled := int(pct * width)
	return fmt.Sprintf("[%s%s] %.1f%%",
		strings.Repeat("#", filled), strings.Repeat(" ", width-filled),
		float64(used)/float64(quota)*100)
}

// quotaText renders a quota, naming a plan that includes none rather than
// printing a bare 0 the reader has to interpret.
func quotaText(quota int64) string {
	if quota <= 0 {
		return "no included quota"
	}
	return humanCount(quota)
}

// humanCount groups a request count, because seven digits are unreadable.
func humanCount(n int64) string {
	s := fmt.Sprintf("%d", n)
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	return string(out)
}

// until renders how long is left, for a reader who does not want to subtract
// dates in their head.
func until(t time.Time) string {
	d := time.Until(t)
	switch {
	case d <= 0:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("in %dh", int(d.Hours()))
	default:
		return fmt.Sprintf("in %dd", int(d.Hours()/24))
	}
}
