package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/pflag"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
)

func printHelpPlans() {
	fmt.Printf(
		`Usage: %[1]s plans [<plan>] [<opts>]

Description:
  The plans on sale, and the one your organization is on. Name a plan by its
  key, the first column, for a link to each of its prices.

  Nothing is bought here: a person opens the link, signs in to the console and
  reviews the change there. Prices are before any sales tax. Any API key may ask.

Examples:
  $ %[1]s plans
  $ %[1]s plans --json

Options:
  --json, -j
    output the API's answer as JSON, every link included.
  --retries <n>
    retries per request.
  --help, -h
    show help.
`, progBase)
}

func cmdPlans() error {
	var fJSON bool
	globalFlags()
	lookupFlags()
	pflag.BoolVarP(&fJSON, "json", "j", false, "output JSON.")
	args := parseSubFlags()

	if fHelp {
		printHelpPlans()
		return nil
	}
	if len(args) > 1 {
		return fmt.Errorf("usage: %s plans [<plan>]", progBase)
	}
	var flagErr error
	pflag.Visit(func(f *pflag.Flag) {
		if flagErr == nil && f.Value.Type() != "bool" && strings.TrimSpace(f.Value.String()) == "" {
			flagErr = fmt.Errorf("--%s is empty", f.Name)
		}
	})
	if flagErr != nil {
		return flagErr
	}

	fNoCache = true
	client, err := NewClient()
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.requireKey("listing the plans"); err != nil {
		return err
	}
	r, err := client.api.Billing.Plans(context.Background())
	if err != nil {
		return explainAccount(err, permission{}, nil)
	}
	if len(args) == 1 {
		return showPlan(r, args[0], fJSON)
	}
	if fJSON {
		return emitJSON(r)
	}
	return listPlans(r)
}

func listPlans(r *vpndetection.BillingPlans) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "\tPLAN\tNAME\tLOOKUPS A MONTH\tPRICE")
	for _, p := range r.Plans {
		marker := " "
		if p.Key == r.Current.Key {
			marker = "*"
		}
		prices := make([]string, len(p.Prices))
		for i, price := range p.Prices {
			prices[i] = priceText(r.Currency, price)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", marker, p.Key, p.Name, humanCount(p.RequestsPerMonth),
			strings.Join(prices, ", "))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Printf("\nyour plan  %s\n", r.Current.Name)
	if r.Scheduled != nil {
		when := ""
		if r.Scheduled.EffectiveAt != nil {
			when = ", from " + r.Scheduled.EffectiveAt.Format(time.DateOnly)
		}
		fmt.Printf("next       %s%s\n", r.Scheduled.Name, when)
	}
	if blocked := blockedText(r); blocked != "" {
		fmt.Printf("\n%s\n", blocked)
		return nil
	}
	fmt.Printf("\n`%s plans <plan>` prints the links where a person can take one.\n", progBase)
	return nil
}

func showPlan(r *vpndetection.BillingPlans, key string, asJSON bool) error {
	for _, p := range r.Plans {
		if !strings.EqualFold(p.Key, key) {
			continue
		}
		if asJSON {
			// The whole answer, which says what currency it is in and why a link is missing.
			one := *r
			one.Plans = []vpndetection.BillingPlan{p}
			return emitJSON(one)
		}
		fmt.Printf("%s (%s), %s lookups a month\n", p.Name, p.Key, humanCount(p.RequestsPerMonth))
		for _, price := range p.Prices {
			link := "no link"
			switch {
			case price.PaymentURL != nil:
				link = *price.PaymentURL
			case p.Key == r.Current.Key && price.Interval == deref(r.Current.Interval):
				link = "no link: your organization has this one"
			case r.Scheduled != nil && p.Key == r.Scheduled.Key && price.Interval == deref(r.Scheduled.Interval):
				link = "no link: your organization moves to this one"
			}
			fmt.Printf("\n%s\n  %s\n", priceText(r.Currency, price), link)
		}
		if blocked := blockedText(r); blocked != "" {
			fmt.Printf("\n%s\n", blocked)
		}
		return nil
	}
	return fmt.Errorf("no plan %q on sale; `%s plans` lists them", key, progBase)
}

// blockedText is why no plan has a link right now, or "".
func blockedText(r *vpndetection.BillingPlans) string {
	switch deref(r.BlockedBy) {
	case "":
		return ""
	case "BILLING":
		return "No plan can be taken right now: Billing in the console says what it needs from someone who manages it."
	case "MANAGED":
		return "Your plan is set by us or bought in a marketplace, so it can't be changed here."
	}
	return "No plan can be taken right now: " + *r.BlockedBy
}

// priceText is a price as the API gives it, in cents of its currency.
func priceText(currency string, p vpndetection.BillingPrice) string {
	return fmt.Sprintf("%d.%02d %s a %s", p.AmountCents/100, p.AmountCents%100, currency, p.Interval)
}
