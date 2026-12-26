package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mslmio/libgo-complete/install"
)

func printHelpCompletion() {
	fmt.Printf(
		`Usage: %[1]s completion [install | uninstall | bash | zsh | fish]

Description:
  Shell auto-completion for commands, flags, and the values flags take.

  'install' writes into every shell it finds; start a new shell afterwards. The
  per-shell subcommands print the line instead, for adding by hand.

Examples:
  $ %[1]s completion install
  $ %[1]s completion bash >> ~/.bashrc

Options:
  --help, -h
    show help.
`, progBase)
}

func cmdCompletion() error {
	globalFlags()
	args := parseSubFlags()

	if fHelp || len(args) != 1 {
		printHelpCompletion()
		return nil
	}

	// The snap's home is its own, so it reaches no shell's startup file. By name, since another snap's
	// terminal, an editor's say, sets the same variables.
	snapped := os.Getenv("SNAP_NAME") == progBase

	var line string
	var err error
	switch sub := strings.ToLower(args[0]); {
	case snapped && (sub == "install" || sub == "uninstall"):
		return fmt.Errorf("the snap cannot change your shell's startup file; "+
			"to complete in bash, add the line `%[1]s completion bash` prints to ~/.bashrc (or zsh, fish)", progBase)
	case sub == "install":
		if err := install.Install(progBase); err != nil {
			return err
		}
		fmt.Println("installed; start a new shell to pick it up")
		return nil
	case sub == "uninstall":
		if err := install.Uninstall(progBase); err != nil {
			return err
		}
		fmt.Println("uninstalled")
		return nil
	case sub == "bash":
		line, err = install.BashCmd(progBase)
	case sub == "zsh":
		line, err = install.ZshCmd(progBase)
	case sub == "fish":
		line, err = install.FishCmd(progBase)
	default:
		printHelpCompletion()
		return fmt.Errorf("%q is not a shell this knows", args[0])
	}
	if err != nil {
		return err
	}
	if snapped {
		// The path is this revision's, gone two updates later.
		line = strings.ReplaceAll(line, filepath.Join(os.Getenv("SNAP"), "bin", progBase), progBase)
	}
	fmt.Println(line)
	return nil
}
