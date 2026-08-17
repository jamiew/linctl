package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/dorkitude/linctl/pkg/api"
	"github.com/dorkitude/linctl/pkg/auth"
	"github.com/dorkitude/linctl/pkg/output"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// checkoutRemote is the remote linctl looks in for an existing issue branch.
// resolveGitHubRepoFromOrigin assumes the same remote.
const checkoutRemote = "origin"

// checkoutPlan is the git command to run for an issue branch, worked out from the
// branch's local and remote state.
type checkoutPlan struct {
	// Action is one of: current, switch, track, create.
	Action string
	// Args is the git invocation, empty when we are already on the branch.
	Args []string
}

func planIssueCheckout(branch, currentBranch string, hasLocal, hasRemote bool, base string) checkoutPlan {
	switch {
	case branch == currentBranch:
		return checkoutPlan{Action: "current"}
	case hasLocal:
		return checkoutPlan{Action: "switch", Args: []string{"switch", branch}}
	case hasRemote:
		return checkoutPlan{Action: "track", Args: []string{"switch", "--track", checkoutRemote + "/" + branch}}
	case base != "":
		return checkoutPlan{Action: "create", Args: []string{"switch", "--create", branch, base}}
	default:
		return checkoutPlan{Action: "create", Args: []string{"switch", "--create", branch}}
	}
}

type issueCheckoutResult struct {
	Action     string `json:"action"`
	Branch     string `json:"branch"`
	Base       string `json:"base,omitempty"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
}

var issueCheckoutCmd = &cobra.Command{
	Use:     "checkout ISSUE-ID",
	Aliases: []string{"co"},
	Short:   "Switch to the git branch for an issue",
	Long: `Switch to the git branch Linear generated for an issue, creating it if needed.

The branch name comes from Linear, so it matches the web app's "Copy git branch name"
and stays linked to the issue by Linear's git integration.

If the branch exists locally, linctl switches to it. If it only exists on ` + checkoutRemote + `,
linctl creates a local branch tracking it. Otherwise linctl creates it from the current
HEAD, or from --base.

Examples:
  linctl issue checkout LIN-123
  linctl issue checkout https://linear.app/acme/issue/LIN-123/fix-the-thing
  linctl issue checkout LIN-123 --base main`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		plaintext := viper.GetBool("plaintext")
		jsonOut := viper.GetBool("json")

		if !insideGitWorkTree() {
			output.Error("Not inside a git repository", plaintext, jsonOut)
			os.Exit(1)
		}

		authHeader, err := auth.GetAuthHeader()
		if err != nil {
			output.Error("Not authenticated. Run 'linctl auth' first.", plaintext, jsonOut)
			os.Exit(1)
		}

		client := api.NewClient(authHeader)
		issue, err := client.GetIssue(context.Background(), args[0])
		if err != nil {
			output.Error(fmt.Sprintf("Failed to fetch issue: %v", err), plaintext, jsonOut)
			os.Exit(1)
		}

		branch := strings.TrimSpace(issue.BranchName)
		if branch == "" {
			output.Error(fmt.Sprintf("Linear did not return a branch name for %s", issue.Identifier), plaintext, jsonOut)
			os.Exit(1)
		}

		base, _ := cmd.Flags().GetString("base")
		base = strings.TrimSpace(base)

		plan := planIssueCheckout(
			branch,
			gitCurrentBranch(),
			gitRefExists("refs/heads/"+branch),
			gitRefExists("refs/remotes/"+checkoutRemote+"/"+branch),
			base,
		)

		if len(plan.Args) > 0 {
			if err := runGit(plan.Args...); err != nil {
				output.Error(fmt.Sprintf("Failed to check out %s: %v", branch, err), plaintext, jsonOut)
				os.Exit(1)
			}
		}

		result := issueCheckoutResult{
			Action:     plan.Action,
			Branch:     branch,
			Identifier: issue.Identifier,
			Title:      issue.Title,
			URL:        issue.URL,
		}
		if plan.Action == "create" {
			result.Base = base
		}

		if jsonOut {
			output.JSON(result)
			return
		}

		if plaintext {
			fmt.Printf("%s\t%s\t%s\n", result.Action, result.Branch, result.Identifier)
			return
		}

		fmt.Printf("\n%s %s %s\n", checkoutActionIcon(plan.Action), checkoutActionLabel(plan.Action),
			color.New(color.FgCyan, color.Bold).Sprint(branch))
		fmt.Printf("  %s %s\n",
			color.New(color.FgCyan).Sprint(issue.Identifier),
			issue.Title)
		if issue.URL != "" {
			fmt.Printf("  %s\n", color.New(color.FgBlue, color.Underline).Sprint(issue.URL))
		}
		fmt.Println()
	},
}

func checkoutActionIcon(action string) string {
	if action == "create" {
		return "🌱"
	}
	return "🔀"
}

func checkoutActionLabel(action string) string {
	switch action {
	case "current":
		return "Already on"
	case "track":
		return "Tracking"
	case "create":
		return "Created"
	default:
		return "Switched to"
	}
}

func insideGitWorkTree() bool {
	out, err := exec.Command("git", "rev-parse", "--is-inside-work-tree").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func gitCurrentBranch() string {
	out, err := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func gitRefExists(ref string) bool {
	return exec.Command("git", "show-ref", "--verify", "--quiet", ref).Run() == nil
}

func runGit(args ...string) error {
	command := exec.Command("git", args...)
	// git's progress goes to stderr so that --json and --plaintext output stays
	// the only thing on stdout.
	command.Stdout = os.Stderr
	command.Stderr = os.Stderr
	return command.Run()
}

func init() {
	issueCmd.AddCommand(issueCheckoutCmd)
	issueCheckoutCmd.Flags().String("base", "", "Branch to create the issue branch from (default: current HEAD)")
}
