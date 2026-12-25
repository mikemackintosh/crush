package cmd

import (
	"fmt"
	"strconv"

	"github.com/charmbracelet/crush/internal/commandrules"
	"github.com/spf13/cobra"
)

var rulesCmd = &cobra.Command{
	Use:   "rules",
	Short: "List the ssh and sudo commands allowed in this project",
	Long:  "List the ssh and sudo commands that run without asking in this project. Crush adds them when you answer a prompt with \"Allow Similar in Project\".",
	Example: `
# List the rules of the current project
crush rules

# Remove the second one
crush rules remove 2
  `,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cwd, err := ResolveCwd(cmd)
		if err != nil {
			return err
		}
		rules, err := commandrules.List(cwd)
		if err != nil {
			return err
		}
		if len(rules) == 0 {
			cmd.Println("No ssh or sudo commands are allowed in this project yet.")
		}
		for i, rule := range rules {
			cmd.Printf("%d. %s\n", i+1, rule)
		}
		return nil
	},
}

var rulesRemoveCmd = &cobra.Command{
	Use:   "remove <number>",
	Short: "Remove a rule by its number in the list",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cwd, err := ResolveCwd(cmd)
		if err != nil {
			return err
		}
		rules, err := commandrules.List(cwd)
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 || n > len(rules) {
			return fmt.Errorf("no rule number %s", args[0])
		}
		if err := commandrules.Remove(cwd, rules[n-1:n]); err != nil {
			return err
		}
		cmd.Printf("Removed: %s\n", rules[n-1])
		return nil
	},
}

func init() {
	rulesCmd.AddCommand(rulesRemoveCmd)
}
