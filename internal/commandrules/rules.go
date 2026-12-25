// Package commandrules decides which privileged commands (ssh and sudo) may
// run without asking, from choices the user made earlier in the same project.
package commandrules

import (
	"bytes"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// Rule allows one command, or with Similar every command that starts with it.
type Rule struct {
	// Host is the ssh destination, empty for this machine.
	Host    string `json:"host,omitempty"`
	Command string `json:"command"`
	Similar bool   `json:"similar,omitempty"`
}

func (r Rule) String() string {
	s := r.Command
	if r.Host != "" {
		s = "ssh " + r.Host + ": " + s
	}
	if r.Similar {
		s += " …"
	}
	return s
}

// Subcommands and programs whose arguments can be left open. Everything else
// is remembered word for word: many programs run other programs when asked to
// (find -exec, docker run, tar), so an open-ended rule for a program that is
// not known here could allow anything.
var (
	similarSubcommands = map[string][]string{
		"docker":    {"images", "info", "inspect", "logs", "ps", "restart", "start", "stats", "stop", "top", "version"},
		"launchctl": {"list", "print"},
		"systemctl": {"is-active", "is-enabled", "list-unit-files", "list-units", "reload", "restart", "show", "start", "status", "stop"},
		"tailscale": {"ip", "ping", "status"},
	}
	similarPrograms = []string{
		"cat", "df", "du", "free", "grep", "head", "id", "ls", "ps", "pwd",
		"stat", "tail", "uname", "uptime", "wc", "whoami",
	}
)

// neverSudo stays blocked whoever asks, like the bare commands do.
var neverSudo = []string{"rm", "rmdir"}

// Gated reports whether args runs a command that needs the user's word.
func Gated(args []string) bool {
	return len(args) > 0 && (program(args[0]) == "ssh" || program(args[0]) == "sudo")
}

// Forbidden reports whether args is a sudo command that no approval unlocks.
func Forbidden(args []string) bool {
	if !Gated(args) || program(args[0]) != "sudo" {
		return false
	}
	_, rest, ok := splitSudo(args)
	if !ok {
		// Options this package does not know. Be wary of any mention.
		return slices.ContainsFunc(args[1:], func(a string) bool { return slices.Contains(neverSudo, program(a)) })
	}
	return len(rest) > 0 && slices.Contains(neverSudo, program(rest[0]))
}

func program(path string) string { return strings.ToLower(filepath.Base(path)) }

// Inspection is what a shell command would do with ssh and sudo.
type Inspection struct {
	// Calls are the privileged calls, as the arguments they will run with.
	Calls [][]string
	// Rules would allow all of Calls. Empty when they cannot be remembered.
	Rules []Rule
	// Dynamic means some call depends on variables, globs or the like, so
	// that what it runs is only known once it does.
	Dynamic bool
	// Standalone means the command is a single privileged call and no more.
	Standalone bool
}

// Gated reports whether the command needs the user's word.
func (i Inspection) Gated() bool { return i.Dynamic || len(i.Calls) > 0 }

// Has reports whether args is one of the calls that were inspected.
func (i Inspection) Has(args []string) bool {
	return slices.ContainsFunc(i.Calls, func(c []string) bool { return slices.Equal(c, args) })
}

// Inspect finds the ssh and sudo calls in a shell command. Calls it cannot
// see, such as those made by a script, are left for the caller to check when
// they happen.
func Inspect(command string) Inspection {
	var result Inspection
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return result
	}
	memorable := true
	syntax.Walk(file, func(node syntax.Node) bool {
		call, ok := node.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		name, ok := literal(call.Args[0])
		if !ok || !Gated([]string{name}) {
			return true
		}
		args := make([]string, 0, len(call.Args))
		for _, word := range call.Args {
			arg, ok := literal(word)
			if !ok {
				result.Dynamic = true
				return true
			}
			args = append(args, arg)
		}
		// Assignments such as PATH=. change what the call means.
		rules, ok := RulesFor(args)
		memorable = memorable && ok && len(call.Assigns) == 0
		result.Calls = append(result.Calls, args)
		result.Rules = append(result.Rules, rules...)
		return true
	})
	if result.Dynamic || !memorable {
		result.Rules = nil
	}
	result.Rules = unique(result.Rules)
	if len(file.Stmts) == 1 && len(result.Calls) == 1 {
		call, ok := file.Stmts[0].Cmd.(*syntax.CallExpr)
		if ok && plain(file.Stmts[0]) && len(call.Args) > 0 {
			name, _ := literal(call.Args[0])
			result.Standalone = Gated([]string{name})
		}
	}
	return result
}

// RulesFor returns the rules that would allow a privileged call, or false if
// no rule can describe it safely.
func RulesFor(args []string) ([]Rule, bool) {
	if !Gated(args) || Forbidden(args) {
		return nil, false
	}
	// A program of the same name elsewhere is not the one being approved.
	if name := program(args[0]); args[0] != name && args[0] != "/usr/bin/"+name {
		return nil, false
	}
	if program(args[0]) == "sudo" {
		return []Rule{ruleFor("", args, quote(args))}, true
	}
	host, remote, ok := splitSSH(args)
	if !ok {
		return nil, false
	}
	return remoteRules(host, remote)
}

// ruleFor describes one command. source is its exact text.
func ruleFor(host string, args []string, source string) Rule {
	prefix, rest := "", args
	if args[0] == "sudo" {
		var ok bool
		if prefix, rest, ok = splitSudo(args); !ok || len(rest) == 0 {
			return Rule{Host: host, Command: source}
		}
		prefix += " "
	}
	switch {
	case slices.Contains(similarPrograms, rest[0]):
		return Rule{Host: host, Command: prefix + rest[0], Similar: true}
	case len(rest) > 1 && slices.Contains(similarSubcommands[rest[0]], rest[1]):
		return Rule{Host: host, Command: prefix + rest[0] + " " + rest[1], Similar: true}
	}
	return Rule{Host: host, Command: source}
}

// remoteRules reads the command line that ssh hands to the remote shell. Each
// command in it needs a rule of its own, or "uptime; anything" would pass as
// uptime.
func remoteRules(host, command string) ([]Rule, bool) {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) == 0 {
		return nil, false
	}
	var rules []Rule
	var visit func(stmt *syntax.Stmt) bool
	visit = func(stmt *syntax.Stmt) bool {
		if !plain(stmt) {
			return false
		}
		switch cmd := stmt.Cmd.(type) {
		case *syntax.BinaryCmd:
			return visit(cmd.X) && visit(cmd.Y)
		case *syntax.CallExpr:
			if len(cmd.Assigns) > 0 || len(cmd.Args) == 0 {
				return false
			}
			args := make([]string, 0, len(cmd.Args))
			for i, word := range cmd.Args {
				arg, ok := literal(word)
				if !ok {
					// A glob among the arguments is harmless, as the source
					// text keeps it. One in the command name is not.
					if !fixed(word) || i == 0 {
						return false
					}
					arg = "*"
				}
				args = append(args, arg)
			}
			var source bytes.Buffer
			if err := syntax.NewPrinter(syntax.SingleLine(true)).Print(&source, cmd); err != nil {
				return false
			}
			rules = append(rules, ruleFor(host, args, source.String()))
			return true
		}
		return false
	}
	for _, stmt := range file.Stmts {
		if !visit(stmt) {
			return nil, false
		}
	}
	return unique(rules), true
}

// plain reports whether a statement only runs its command: not in the
// background, and without redirecting anywhere but to /dev/null.
func plain(stmt *syntax.Stmt) bool {
	if stmt.Background || stmt.Coprocess || stmt.Disown {
		return false
	}
	for _, r := range stmt.Redirs {
		target := ""
		if r.Word != nil {
			target = r.Word.Lit()
		}
		switch r.Op {
		case syntax.RdrOut, syntax.RdrAll, syntax.AppOut:
			if target != "/dev/null" {
				return false
			}
		case syntax.DplOut:
			if target != "1" && target != "2" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// fixed reports whether a word contains nothing the shell would compute.
func fixed(word *syntax.Word) bool {
	ok := true
	syntax.Walk(word, func(node syntax.Node) bool {
		switch node.(type) {
		case nil, *syntax.Word, *syntax.Lit, *syntax.SglQuoted, *syntax.DblQuoted:
		default:
			ok = false
		}
		return ok
	})
	return ok
}

// literal returns the value of a word that is the same whenever it runs.
func literal(word *syntax.Word) (string, bool) {
	if !fixed(word) {
		return "", false
	}
	for _, part := range word.Parts {
		if lit, ok := part.(*syntax.Lit); ok && strings.ContainsAny(lit.Value, "*?[{~") {
			return "", false
		}
	}
	// A nil config would be shared, and written to, by every caller.
	value, err := expand.Literal(&expand.Config{}, word)
	return value, err == nil
}

var (
	validHost = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]*$`)
	validUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	validPort = regexp.MustCompile(`^[0-9]+$`)
)

// sshOptions are the -o settings that change nothing about what runs or where.
// Others, like ProxyCommand and LocalCommand, run programs on this machine.
var sshOptions = []string{
	"batchmode", "connecttimeout", "connectionattempts", "loglevel",
	"requesttty", "serveralivecountmax", "serveraliveinterval",
}

// splitSSH returns the destination and the remote command line. It is false
// for options a rule could not account for, and for a login without a command.
func splitSSH(args []string) (host, command string, ok bool) {
	port := ""
	i := 1
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch args[i] {
		case "-4", "-6", "-C", "-T", "-n", "-q", "-t", "-v":
			continue
		case "-i", "-o", "-p":
		default:
			option, isOption := strings.CutPrefix(args[i], "-o")
			if !isOption || !safeSSHOption(option) {
				return "", "", false
			}
			continue
		}
		if i+1 >= len(args) {
			return "", "", false
		}
		value := args[i+1]
		if args[i] == "-o" && !safeSSHOption(value) || args[i] == "-p" && !validPort.MatchString(value) {
			return "", "", false
		}
		if args[i] == "-p" {
			port = "-p " + value + " "
		}
		i++
	}
	// Options may also follow the destination, before the command.
	if i+1 >= len(args) || !validHost.MatchString(args[i]) || strings.HasPrefix(args[i+1], "-") {
		return "", "", false
	}
	return port + args[i], strings.Join(args[i+1:], " "), true
}

func safeSSHOption(option string) bool {
	key, _, _ := strings.Cut(option, "=")
	key, _, _ = strings.Cut(strings.TrimSpace(key), " ")
	return slices.Contains(sshOptions, strings.ToLower(key))
}

// splitSudo returns how sudo is used and the command it runs. It is false for
// options, like a login shell, and for environment changes.
func splitSudo(args []string) (prefix string, rest []string, ok bool) {
	prefix = "sudo"
	i := 1
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch args[i] {
		case "-n":
		case "-u":
			if i+1 >= len(args) || !validUser.MatchString(args[i+1]) {
				return "", nil, false
			}
			i++
			prefix = "sudo -u " + args[i]
		default:
			return "", nil, false
		}
	}
	if i < len(args) && strings.Contains(args[i], "=") {
		return "", nil, false
	}
	return prefix, args[i:], true
}

func quote(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		q, err := syntax.Quote(arg, syntax.LangBash)
		if err != nil {
			q = arg
		}
		quoted[i] = q
	}
	return strings.Join(quoted, " ")
}

func unique(rules []Rule) []Rule {
	var out []Rule
	for _, r := range rules {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}
