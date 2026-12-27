package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	iputil "github.com/mslmio/libgo-iputil"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"

	"github.com/vpndetection-io/cli/v2/lib"
)

// chunkSize is how many addresses are looked up per batch.
//
// The input is unbounded - a single `8.0.0.0/8` argument is 16.7 million
// addresses - so it is consumed in chunks rather than collected. Each chunk is
// one SDK batch, whose answers are emitted and dropped before the next chunk is
// read, which puts a fixed ceiling on memory whatever was typed.
const chunkSize = 10_000

// listInput is where a lookup reads addresses from: its arguments, the files
// they name, and standard input where an argument is "-" or there is none.
var listInput = iputil.Opts{Stdin: true, DashStdin: true, Files: true, LooseLists: true}

// lookupOpts is what the lookup commands were asked for.
type lookupOpts struct {
	// format is the explicit --format, or "" to choose by answer count.
	format lib.Format
	// forceBulk skips the single-answer form even for one address, which is
	// what the explicit `bulk` subcommand wants so its output shape is
	// predictable in a script.
	forceBulk  bool
	fields     []string
	showAbsent bool
	// agent is a visitor's User-Agent, sent with every address, or "" for none.
	agent string
	// input controls where addresses are read from.
	input iputil.Opts
}

// runLookup reads the addresses args and standard input give and answers them.
//
// One address gets the readable block; more than one gets the machine format.
// That is decided by how many addresses the input RESOLVES to, not by how many
// arguments there were: a single `10.0.0.0/30` is four addresses and a single
// `10.0.0.1/32` is one.
func runLookup(ctx context.Context, args []string, opts lookupOpts) error {
	if err := checkArgs(args); err != nil {
		return err
	}
	client, err := NewClient()
	if err != nil {
		return err
	}
	defer client.Close()

	var (
		chunk      []string
		writer     lib.Writer
		flushed    bool
		unanswered bool
		cappedErr  error
		skipped    iputil.Skipped
	)
	leftOut := leftOutNote{open: opts.fields}
	opts.input.Skipped = &skipped

	// Buffered until the shape is known, because the format depends on the
	// answer count and nothing may be written before that is settled. The wait
	// is bounded by chunkSize, not by the size of the input.
	openWriter := func(single bool) {
		format := opts.format
		if format == "" {
			format = lib.FormatJSON
			if single {
				format = lib.Format(gConfig.Format)
				if format == "" {
					format = lib.FormatPretty
				}
			}
		}
		writer = lib.NewWriter(os.Stdout, format, lib.Opts{
			Fields:     opts.fields,
			ShowAbsent: opts.showAbsent,
			AgentSent:  opts.agent != "",
			Color:      !color.NoColor,
			Terminal:   term.IsTerminal(int(os.Stdout.Fd())),
			Errors:     os.Stderr,
		})
	}

	flush := func() error {
		if len(chunk) == 0 {
			return nil
		}
		if writer == nil {
			openWriter(!flushed && len(chunk) == 1 && !opts.forceBulk)
		}
		flushed = true
		answers, err := client.LookupBatch(ctx, chunk, opts.agent)
		if err != nil {
			return explain(err)
		}
		for _, ip := range chunk {
			answer, ok := answers[ip]
			if !ok {
				continue
			}
			if answer.Err != nil && answer.Result == nil {
				unanswered = true
				if err := writer.WriteError(ip, answer.Err); err != nil {
					return err
				}
				continue
			}
			if answer.Err != nil && cappedErr == nil {
				cappedErr = answer.Err
			}
			if err := writer.Write(ip, answer.Result); err != nil {
				return err
			}
			leftOut.judge(answer)
		}
		chunk = chunk[:0]
		return nil
	}

	walkErr := iputil.WalkAddrs(args, opts.input, func(addr netip.Addr) error {
		chunk = append(chunk, addr.String())
		if len(chunk) < chunkSize {
			return nil
		}
		return flush()
	})
	if walkErr != nil {
		return walkErr
	}
	if err := flush(); err != nil {
		return err
	}

	if writer == nil {
		noteSkipped(skipped)
		return errNoInput
	}
	if err := writer.Close(); err != nil {
		return err
	}
	leftOut.print()
	noteSkipped(skipped)
	if cappedErr != nil {
		return explain(cappedErr)
	}
	if unanswered {
		return errUnanswered
	}
	return nil
}

// noteSkipped says on standard error what a file or a pipe held that was not
// looked up. A list's header is normal, so it is no failure, and the first entry
// is what tells a header from a list this read wrongly.
func noteSkipped(skipped iputil.Skipped) {
	switch skipped.Count {
	case 0:
	case 1:
		fmt.Fprintf(os.Stderr, "skipped 1 entry that is no IP address: %.60q\n", skipped.First)
	default:
		fmt.Fprintf(os.Stderr, "skipped %d entries that are no IP address, the first: %.60q\n",
			skipped.Count, skipped.First)
	}
}

// leftOutNote says on standard error which of the --field selection the plan does
// not include. Its answer is then {} or a '-', which reads as "nothing there"
// to whoever does not know that a plan leaves fields out.
type leftOutNote struct {
	// open is the fields no answer has settled yet.
	open   []string
	out    []string
	cached bool
}

// judge reads answers until one settles every field, since one plan is behind
// them all. Not a bogon's, which no plan gives, nor a capped one, which has the
// basics alone.
func (n *leftOutNote) judge(answer Answer) {
	if len(n.open) == 0 || answer.Err != nil || answer.Result.IsBogon || reduced(answer.Result) {
		return
	}
	out, unsettled, err := lib.LeftOut(answer.Result, n.open)
	if err != nil {
		return
	}
	n.open = unsettled
	for _, f := range out {
		if !slices.Contains(n.out, f) {
			n.out = append(n.out, f)
			n.cached = n.cached || answer.Cached
		}
	}
}

func (n *leftOutNote) print() {
	if len(n.out) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "not on your plan, so left out of the answer: %s (see %s)\n",
		strings.Join(n.out, ", "), plansURL)
	if n.cached {
		fmt.Fprintln(os.Stderr, "that answer is from the cache; if your plan has changed since, add --nocache")
	}
}

// plansURL is the docs page listing which plan answers which field.
const plansURL = "https://docs.vpndetection.io/get-started/plans-and-fields"

// checkArgs refuses an argument that is no address, range or CIDR and names no readable file.
// iputil skips such a token, which is right for a list file's header line but not for something
// typed: `vpnd 1.1.1.1 adresses.txt` would answer for one address and exit 0 over the misspelled file.
func checkArgs(args []string) error {
	for _, arg := range args {
		if arg == "-" {
			continue
		}
		in := iputil.Classify(arg)
		if in.Kind == iputil.KindASN {
			return fmt.Errorf("%q is an AS number; look up an IP, CIDR or range", arg)
		}
		if in.Kind == iputil.KindUnknown && !iputil.FileExists(arg) {
			return fmt.Errorf("%q is not an IP, CIDR, range or readable file", arg)
		}
	}
	return nil
}

// errNoInput is returned when the command found nothing to look up.
var errNoInput = errors.New("no addresses in input")

// errUnanswered is returned once every answer is written, when at least one
// address got its error in place of an answer. It only sets the exit status,
// so that a refused key or a spent quota fails a script rather than reading
// as an answer. A capped answer, printed with the rest, returns its error in
// its place, which names the quota.
var errUnanswered = errors.New("not every address was answered")

// writeOne renders one answer in the chosen format.
func writeOne(ip string, answer *vpndetection.Result, opts lookupOpts) error {
	format := opts.format
	if format == "" {
		format = lib.Format(gConfig.Format)
		if format == "" {
			format = lib.FormatPretty
		}
	}
	w := lib.NewWriter(os.Stdout, format, lib.Opts{
		Fields:     opts.fields,
		ShowAbsent: opts.showAbsent,
		Color:      !color.NoColor,
		Terminal:   term.IsTerminal(int(os.Stdout.Fd())),
	})
	if err := w.Write(ip, answer); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	leftOut := leftOutNote{open: opts.fields}
	leftOut.judge(Answer{Result: answer})
	leftOut.print()
	return nil
}

// userAgentFlag registers --user-agent, which the lookups of addresses take and
// myip does not.
func userAgentFlag() *string {
	return pflag.String("user-agent", "", "a visitor's User-Agent, checked against each address.")
}

// formatFlags registers the output options the lookup commands share, and
// returns a function resolving them into a lookupOpts.
func formatFlags() func() (lookupOpts, error) {
	var (
		fFields     []string
		fFormat     string
		fJSON       bool
		fJSONL      bool
		fCSV        bool
		fYAML       bool
		fPretty     bool
		fShowAbsent bool
	)
	pflag.StringSliceVarP(&fFields, "field", "f", nil, "only these fields, comma separated.")
	pflag.StringVar(&fFormat, "format", "", "output format: pretty, json, jsonl, csv, yaml.")
	pflag.BoolVarP(&fJSON, "json", "j", false, "output JSON.")
	pflag.BoolVar(&fJSONL, "jsonl", false, "output one JSON object per line.")
	pflag.BoolVarP(&fCSV, "csv", "c", false, "output CSV.")
	pflag.BoolVarP(&fYAML, "yaml", "y", false, "output YAML.")
	pflag.BoolVarP(&fPretty, "pretty", "p", false, "output the readable block.")
	pflag.BoolVar(&fShowAbsent, "show-absent", false, "show fields this plan does not include.")

	return func() (lookupOpts, error) {
		opts := lookupOpts{
			fields:     fFields,
			showAbsent: fShowAbsent,
			input:      listInput,
		}
		// The shorthands are conveniences for --format, and giving two of them
		// is a contradiction rather than a precedence question.
		chosen := map[string]bool{}
		if fJSON {
			chosen["json"] = true
		}
		if fJSONL {
			chosen["jsonl"] = true
		}
		if fCSV {
			chosen["csv"] = true
		}
		if fYAML {
			chosen["yaml"] = true
		}
		if fPretty {
			chosen["pretty"] = true
		}
		if fFormat != "" {
			chosen[fFormat] = true
		}
		if len(chosen) > 1 {
			return opts, fmt.Errorf("pick one output format, not %d", len(chosen))
		}
		for name := range chosen {
			format, err := lib.ParseFormat(name)
			if err != nil {
				return opts, err
			}
			opts.format = format
		}
		if err := lib.ValidateFields(opts.fields); err != nil {
			return opts, err
		}
		return opts, nil
	}
}
