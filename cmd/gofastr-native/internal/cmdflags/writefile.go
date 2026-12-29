package cmdflags

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

type CheckRule struct {
	Bad bool
	Msg string
}

func FirstCheckErr(rules ...CheckRule) error {
	for _, r := range rules {
		if r.Bad {
			return errors.New(r.Msg)
		}
	}
	return nil
}

func IsHelpArg(args []string) bool {
	return len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help")
}

func NewCmdFlagSet(name, usage string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	return fs
}

func ParseCmdFlags(fs *flag.FlagSet, args []string, stderr io.Writer, checkNArg bool) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, true
		}
		return 2, true
	}
	if checkNArg && fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2, true
	}
	return 0, false
}
