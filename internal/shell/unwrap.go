package shell

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// maxUnwrap bounds how many commands inside commands are looked at.
const maxUnwrap = 8

// launcher describes a command that runs the command in its arguments.
type launcher struct {
	valueFlags  string   // Short flags followed by a value.
	valueLong   []string // Long flags followed by a value as its own argument.
	positionals int      // Arguments of its own before the command.
}

var launchers = map[string]launcher{
	"caffeinate": {valueFlags: "tw"},
	"command":    {},
	"env":        {valueFlags: "uCP", valueLong: []string{"--unset", "--chdir"}},
	"exec":       {valueFlags: "a"},
	"ionice":     {valueFlags: "cnp"},
	"nice":       {valueFlags: "n", valueLong: []string{"--adjustment"}},
	"nohup":      {},
	"setsid":     {},
	"stdbuf":     {valueFlags: "ioe", valueLong: []string{"--input", "--output", "--error"}},
	"time":       {valueFlags: "fo"},
	"timeout":    {valueFlags: "sk", valueLong: []string{"--signal", "--kill-after"}, positionals: 1},
	"xargs": {
		valueFlags: "EILPRSJadns",
		valueLong:  []string{"--arg-file", "--delimiter", "--max-args", "--max-chars", "--max-lines", "--max-procs"},
	},
}

var shells = []string{"sh", "bash", "zsh", "dash", "ksh"}

// commandName returns the plain name of a command that may be given as a path.
func commandName(arg string) string {
	name := filepath.Base(arg)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		// Their file systems find rm under RM as well.
		name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	}
	return name
}

// commandsIn returns the commands that running args would run, as far as can
// be told from the arguments: args itself, and whatever a launcher, a `sh -c`
// script or find would start.
//
// This catches the ordinary ways around a block list. It cannot catch all of
// them: any program able to delete a file or open a connection will do.
func commandsIn(args []string) [][]string {
	return appendCommands(nil, args, maxUnwrap)
}

func appendCommands(found [][]string, args []string, depth int) [][]string {
	if len(args) == 0 || depth == 0 {
		return found
	}
	found = append(found, args)
	name := commandName(args[0])

	switch {
	case slices.Contains(shells, name):
		for i, arg := range args[1:] {
			// Flags can be combined, as in `bash -ec`.
			isC := strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.HasSuffix(arg, "c")
			if isC && i+2 < len(args) {
				return appendScript(found, args[i+2], depth-1)
			}
		}
	case name == "find":
		for i, arg := range args {
			switch arg {
			case "-delete":
				found = append(found, []string{"rm"})
			case "-exec", "-execdir", "-ok", "-okdir":
				found = appendCommands(found, args[i+1:], depth-1)
			}
		}
	case name == "env" && slices.ContainsFunc(args, isEnvSplit):
		i := slices.IndexFunc(args, isEnvSplit)
		script := strings.TrimPrefix(strings.TrimPrefix(args[i], "--split-string="), "-S")
		return appendScript(found, strings.Join(append([]string{script}, args[i+1:]...), " "), depth-1)
	default:
		if l, ok := launchers[name]; ok {
			return appendCommands(found, l.command(args[1:]), depth-1)
		}
	}
	return found
}

func isEnvSplit(arg string) bool {
	return strings.HasPrefix(arg, "-S") || strings.HasPrefix(arg, "--split-string=")
}

// command returns what follows the launcher's own flags and arguments.
func (l launcher) command(args []string) []string {
	positionals := l.positionals
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			i += positionals
			return args[min(i+1, len(args)):]
		case strings.HasPrefix(arg, "--"):
			if slices.Contains(l.valueLong, arg) {
				i++
			}
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			// The value is the rest of the argument, or else the next one.
			if at := strings.IndexAny(arg[1:], l.valueFlags); at >= 0 && at == len(arg)-2 {
				i++
			}
		case isAssignment(arg):
			// `env NAME=value command`.
		case positionals > 0:
			positionals--
		default:
			return args[i:]
		}
	}
	return nil
}

func isAssignment(arg string) bool {
	name, _, ok := strings.Cut(arg, "=")
	return ok && syntax.ValidName(name)
}

// appendScript adds the commands of a shell script.
func appendScript(found [][]string, script string, depth int) [][]string {
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		return found
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		call, ok := node.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		args := make([]string, len(call.Args))
		for i, word := range call.Args {
			// A word that depends on running something stays empty.
			// A nil config would be shared, and written to, by every caller.
			args[i], _ = expand.Literal(&expand.Config{}, word)
		}
		found = appendCommands(found, args, depth)
		return true
	})
	return found
}
