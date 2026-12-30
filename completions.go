package main

import (
	"maps"

	complete "github.com/mslmio/libgo-complete"
	"github.com/mslmio/libgo-complete/predict"
	"github.com/vpndetection-io/cli/v2/lib"
)

// formats is every --format value, offered wherever one is taken.
var formats = predict.Set([]string{"pretty", "json", "jsonl", "csv", "yaml"})

// dbFormats is every file a database is published as.
var dbFormats = predict.Set([]string{"csvgz", "mmdb"})

// outputFlags are the ones every lookup command shares.
func outputFlags() map[string]complete.Predictor {
	return map[string]complete.Predictor{
		"--field": predict.Set(lib.Columns), "-f": predict.Set(lib.Columns),
		"--format":      formats,
		"--json":        predict.Nothing,
		"-j":            predict.Nothing,
		"--jsonl":       predict.Nothing,
		"--csv":         predict.Nothing,
		"-c":            predict.Nothing,
		"--yaml":        predict.Nothing,
		"-y":            predict.Nothing,
		"--pretty":      predict.Nothing,
		"-p":            predict.Nothing,
		"--show-absent": predict.Nothing,
		"--nocolor":     predict.Nothing,
		"--nocache":     predict.Nothing,
		"--concurrency": predict.Something,
		"--retries":     predict.Something,
		"--key":         predict.Something,
		"-k":            predict.Something,
		"--session":     sessionNames(),
		"--base-url":    predict.Something,
		"--help":        predict.Nothing,
		"-h":            predict.Nothing,
	}
}

// sessionNames offers the sessions this machine actually holds, which is the
// completion that saves the most typing and the one a static list cannot give.
func sessionNames() complete.Predictor {
	return predict.Func(func(string) []string { return gConfig.SessionNames() })
}

// addressFlags are a lookup of addresses' flags: the output options, and the
// visitor's agent, which myip does not take.
func addressFlags() map[string]complete.Predictor {
	flags := outputFlags()
	flags["--user-agent"] = predict.Something
	return flags
}

var completions = &complete.Command{
	Sub: map[string]*complete.Command{
		"bulk":     {Flags: addressFlags()},
		"myip":     {Flags: outputFlags()},
		"database": databaseCompletions,
		"db":       databaseCompletions,
		"delivery": deliveryCompletions(),
		"usage":    usageCompletions(),
		"key":      keyCompletions(),
		"plans":    takes(jsonFlags, retryFlags),
		"login":    loginCompletions,
		"init":     loginCompletions,
		"logout": {Flags: map[string]complete.Predictor{
			"--session": sessionNames(),
			"--all":     predict.Nothing,
		}},
		"signup":      {Flags: map[string]complete.Predictor{"--no-browser": predict.Nothing}},
		"session":     sessionCompletions,
		"sessions":    sessionCompletions,
		"whoami":      whoamiCompletions,
		"entitlement": whoamiCompletions,
		"cache":       {Args: predict.Set([]string{"info", "clear"})},
		"config": {Args: predict.Set([]string{
			"list", "cache=enable", "cache=disable", "cache_ttl=", "format=",
			"concurrency=", "retries=",
		})},
		"completion": {Args: predict.Set([]string{"install", "uninstall", "bash", "zsh", "fish"})},
		"version":    {},
	},
	Flags: map[string]complete.Predictor{
		"--version": predict.Nothing,
		"--vsn":     predict.Nothing,
		"-v":        predict.Nothing,
		"--help":    predict.Nothing,
		"-h":        predict.Nothing,
	},
}

// databaseCompletions is shared by `database` and its `db` alias, so the two
// cannot drift into offering different subcommands.
var databaseCompletions = &complete.Command{
	Sub: map[string]*complete.Command{
		"list": {Flags: map[string]complete.Predictor{
			"--json": predict.Nothing, "-j": predict.Nothing, "--retries": predict.Something,
		}},
		"metadata": {Flags: map[string]complete.Predictor{"--retries": predict.Something}},
		"checksum": {Flags: map[string]complete.Predictor{
			"--format": dbFormats, "--json": predict.Nothing, "-j": predict.Nothing,
			"--retries": predict.Something,
		}},
		"url": {Flags: map[string]complete.Predictor{
			"--format": dbFormats, "--retries": predict.Something,
		}},
		"downloads": {Flags: map[string]complete.Predictor{
			"--limit": predict.Something, "--json": predict.Nothing, "-j": predict.Nothing,
			"--retries": predict.Something,
		}},
		"download": {Flags: map[string]complete.Predictor{
			"--format":    dbFormats,
			"--stdout":    predict.Nothing,
			"--no-verify": predict.Nothing,
			"--retries":   predict.Something,
		}},
	},
}

type flagSet = map[string]complete.Predictor

// The flags the account commands share: --yes goes to whichever asks before a
// change, and --retries to whichever reads first.
var (
	jsonFlags  = flagSet{"--json": predict.Nothing, "-j": predict.Nothing}
	yesFlags   = flagSet{"--yes": predict.Nothing}
	retryFlags = flagSet{"--retries": predict.Something}
)

// takes is a subcommand offering every flag of the sets given.
func takes(sets ...flagSet) *complete.Command {
	all := flagSet{}
	for _, set := range sets {
		maps.Copy(all, set)
	}
	return &complete.Command{Flags: all}
}

func deliveryCompletions() *complete.Command {
	fields := flagSet{
		"--database": predict.Something, "--name": predict.Something,
		"--mode": predict.Set([]string{"mirror", "archive"}), "--retention-days": predict.Something,
		"--secret-file": predict.Files("*"),
	}
	reads := flagSet{}
	maps.Copy(reads, jsonFlags)
	maps.Copy(reads, retryFlags)
	rows := flagSet{"--limit": predict.Something}
	add := takes(jsonFlags, yesFlags, fields)
	add.Args = predict.Set(kindIDs())
	changes := takes(reads, yesFlags)
	return &complete.Command{Sub: map[string]*complete.Command{
		"list": takes(reads), "get": takes(reads), "setup": takes(retryFlags), "test": takes(jsonFlags),
		"add":      add,
		"update":   takes(reads, yesFlags, fields, flagSet{"--new-host-key": predict.Nothing}),
		"activate": changes, "pause": changes, "resume": changes,
		"send":    takes(reads, yesFlags, flagSet{"--full": predict.Nothing}),
		"history": takes(reads, rows, flagSet{"--page": predict.Something}),
		"events":  takes(reads, rows),
		"resend":  takes(retryFlags, yesFlags), "delete": takes(retryFlags, yesFlags),
		"secret": takes(reads, yesFlags, flagSet{"--rotate": predict.Nothing}),
	}}
}

func usageCompletions() *complete.Command {
	period := flagSet{"--since": predict.Something, "--until": predict.Something}
	named := flagSet{"--name": predict.Something}
	top := takes(jsonFlags, retryFlags, period)
	top.Args = predict.Set(usageRankings)
	return &complete.Command{Sub: map[string]*complete.Command{
		"history":      takes(jsonFlags, retryFlags, period, flagSet{"--by": predict.Set([]string{"status", "key"})}),
		"top":          top,
		"alerts":       takes(jsonFlags, retryFlags),
		"add-alert":    takes(jsonFlags, yesFlags, named),
		"update-alert": takes(jsonFlags, yesFlags, named),
		"delete-alert": takes(yesFlags),
	}}
}

func keyCompletions() *complete.Command {
	secret := flagSet{"--key-file": predict.Files("*")}
	return &complete.Command{Sub: map[string]*complete.Command{
		"add": takes(jsonFlags, yesFlags, secret, flagSet{
			"--name": predict.Something, "--scope": predict.Set([]string{"ip.lookup", "db.download"}),
			"--from": predict.Something, "--expires": predict.Something,
		}),
		"rotate": takes(jsonFlags, yesFlags, secret),
		"revoke": takes(yesFlags),
	}}
}

// loginCompletions is shared by `login` and its `init` alias.
var loginCompletions = &complete.Command{
	Flags: map[string]complete.Predictor{
		"--session":    sessionNames(),
		"--base-url":   predict.Something,
		"--key":        predict.Something,
		"-k":           predict.Something,
		"--no-check":   predict.Nothing,
		"--paste":      predict.Nothing,
		"--no-browser": predict.Nothing,
	},
}

// sessionCompletions is shared by `session` and its `sessions` alias.
var sessionCompletions = &complete.Command{
	Sub: map[string]*complete.Command{
		"list":   {},
		"use":    {Args: sessionNames()},
		"show":   {Args: sessionNames()},
		"rename": {Args: sessionNames()},
		"rm":     {Args: sessionNames()},
	},
}

// whoamiCompletions is shared by `whoami` and its `entitlement` alias.
var whoamiCompletions = &complete.Command{Flags: map[string]complete.Predictor{
	"--json": predict.Nothing, "-j": predict.Nothing,
}}

// handleCompletions answers a shell completion request, if this is one.
func handleCompletions() {
	// Also the top-level flag set, so completing at the very start offers the
	// options an address lookup takes.
	for flag, p := range addressFlags() {
		if _, taken := completions.Flags[flag]; !taken {
			completions.Flags[flag] = p
		}
	}
	completions.Complete(progBase)
}
