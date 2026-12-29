package agent

import (
	"encoding/json"
	"slices"
	"strings"

	"charm.land/fantasy"
	"mvdan.cc/sh/v3/syntax"

	"github.com/charmbracelet/crush/internal/agent/tools"
)

// maxRepositoryRechecks is how many steps in a row may do nothing but ask git
// where things stand. Over 133 recorded turns the longest such stretch in
// ordinary work was 2.
const maxRepositoryRechecks = 5

const (
	repeatedCallsNote = "I stopped because I kept making the same tool call and getting the same result. Tell me how you'd like to go on."
	recheckNote       = "I stopped because I kept checking the state of the repository without changing anything. The last results are above. Tell me how you'd like to go on."
)

// onlyRechecksRepository reports whether each of the last steps only asked git
// for the state of the repository.
//
// hasRepeatedToolCalls misses this loop, since the model words the question
// differently every time: git status, git status --short, git log -3, git log
// -5. Reading files and searching are left alone, as many of those in a row is
// what an investigation looks like.
func onlyRechecksRepository(steps []fantasy.StepResult, limit int) bool {
	if len(steps) < limit {
		return false
	}
	for _, step := range steps[len(steps)-limit:] {
		calls := step.Content.ToolCalls()
		if len(calls) == 0 {
			return false
		}
		for _, call := range calls {
			var params tools.BashParams
			if call.ToolName != tools.BashToolName || json.Unmarshal([]byte(call.Input), &params) != nil {
				return false
			}
			if !isRepositoryCheck(params.Command) {
				return false
			}
		}
	}
	return true
}

// isRepositoryCheck reports whether a command only asks git for the state of
// the repository. Anything it does not recognize counts as real work.
func isRepositoryCheck(command string) bool {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return false
	}
	asksGit, ok := false, true
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.Redirect:
			// 2>&1 and 2>/dev/null write nothing; any other target is a file.
			if target := n.Word.Lit(); n.Op != syntax.DplOut && target != "/dev/null" {
				ok = false
			}
		case *syntax.CallExpr:
			if len(n.Args) == 0 {
				ok = false
				break
			}
			args := make([]string, len(n.Args))
			for i, word := range n.Args {
				args[i] = word.Lit() // empty when quoted or expanded
			}
			switch args[0] {
			case "git":
				asksGit = true
				ok = ok && isGitStateQuery(args[1:])
			case "echo", "printf", "pwd", "date", "true", "cd", "wc", "head", "tail":
				// Around a check these only label or trim its output.
			default:
				ok = false
			}
		}
		return ok
	})
	return ok && asksGit
}

func isGitStateQuery(args []string) bool {
	if len(args) > 1 && args[0] == "-C" {
		args = args[2:]
	}
	if len(args) == 0 {
		return false
	}
	flagsOnly := !slices.ContainsFunc(args[1:], func(arg string) bool {
		return !strings.HasPrefix(arg, "-")
	})
	switch args[0] {
	case "status", "rev-parse", "rev-list":
		return true
	case "log":
		// Looking into the history of a file or a change is not a recheck.
		return !slices.ContainsFunc(args[1:], func(arg string) bool {
			return arg == "--" || arg == "-p" || arg == "--patch" || arg == "--follow" ||
				strings.HasPrefix(arg, "-S") || strings.HasPrefix(arg, "-G") ||
				strings.HasPrefix(arg, "-L") || strings.HasPrefix(arg, "--grep")
		})
	case "diff":
		return flagsOnly // with a path it is reading code
	case "remote":
		return flagsOnly
	case "branch":
		// The same command creates, renames and deletes branches.
		return !slices.ContainsFunc(args[1:], func(arg string) bool {
			return !slices.Contains([]string{"-v", "-vv", "-a", "-r", "--all", "--list", "--show-current"}, arg)
		})
	}
	return false
}
