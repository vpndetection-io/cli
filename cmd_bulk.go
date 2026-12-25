package main

import (
	"context"
	"fmt"
)

func printHelpBulk() {
	fmt.Printf(
		`Usage: %[1]s bulk <ip | cidr | range | file>... [<opts>]

Description:
  Look up many addresses. Identical to the default command except that the
  output shape does not change with the answer count, which is what a script
  wants: one address still prints the machine format rather than the readable
  block.

  An address that could not be answered gets its error in the output, or on
  standard error with --csv, and the command then exits 1, so a script can tell.
  Past your organization's quota the API refuses lookups until it resets.

  A pipe is read when no address or file is given, or where an argument is '-'.
  With no arguments and a terminal, it reads addresses typed one per line and
  stops at a blank line.

  In a file or a pipe, a comma or a semicolon separates two addresses as a space
  does, and quotation marks are dropped. Anything else there is skipped: a line
  on standard error says how many entries were, and shows the first. That does
  not change the exit code.

Examples:
  $ %[1]s bulk 8.8.8.0/24
  $ %[1]s bulk 1.1.1.1 8.8.8.8 --csv
  $ cat addresses.txt | %[1]s bulk --jsonl
  $ cat addresses.txt | %[1]s bulk 1.1.1.1 - --jsonl
  $ %[1]s bulk 66.249.66.1 146.70.116.130 --user-agent 'Googlebot/2.1' --csv

Options:
  Takes every option the default command takes; run '%[1]s --help'.
`, progBase)
}

func cmdBulk() error {
	globalFlags()
	lookupFlags()
	agent := userAgentFlag()
	resolve := formatFlags()
	args := parseSubFlags()

	if fHelp {
		printHelpBulk()
		return nil
	}

	opts, err := resolve()
	if err != nil {
		return err
	}
	opts.forceBulk = true
	opts.agent = *agent
	// Prompting is right here and nowhere else: this command exists to consume
	// a list, so a bare `bulk` at a terminal means "let me type one".
	opts.input.Interactive = true

	err = runLookup(context.Background(), args, opts)
	if err == errNoInput {
		return fmt.Errorf("no addresses found in the input; expected an IP, CIDR, range or file")
	}
	return err
}
