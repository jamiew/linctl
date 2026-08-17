package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestPlanIssueCheckout(t *testing.T) {
	const branch = "fix-the-thing-lin-123"

	cases := []struct {
		name          string
		currentBranch string
		hasLocal      bool
		hasRemote     bool
		base          string
		want          checkoutPlan
	}{
		{
			name:          "already on the branch",
			currentBranch: branch,
			hasLocal:      true,
			want:          checkoutPlan{Action: "current"},
		},
		{
			name:          "local branch exists",
			currentBranch: "main",
			hasLocal:      true,
			want:          checkoutPlan{Action: "switch", Args: []string{"switch", branch}},
		},
		{
			name:          "only on origin",
			currentBranch: "main",
			hasRemote:     true,
			want:          checkoutPlan{Action: "track", Args: []string{"switch", "--track", "origin/" + branch}},
		},
		{
			name:          "local wins over remote",
			currentBranch: "main",
			hasLocal:      true,
			hasRemote:     true,
			want:          checkoutPlan{Action: "switch", Args: []string{"switch", branch}},
		},
		{
			name:          "new branch from HEAD",
			currentBranch: "main",
			want:          checkoutPlan{Action: "create", Args: []string{"switch", "--create", branch}},
		},
		{
			name:          "new branch from base",
			currentBranch: "topic",
			base:          "main",
			want:          checkoutPlan{Action: "create", Args: []string{"switch", "--create", branch, "main"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := planIssueCheckout(branch, tc.currentBranch, tc.hasLocal, tc.hasRemote, tc.base)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("planIssueCheckout = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// useTempGitRepo makes a throwaway repo with one commit on main the working
// directory for the duration of the test.
func useTempGitRepo(t *testing.T) {
	t.Helper()

	original, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	for _, args := range [][]string{
		{"init", "--initial-branch=main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "linctl test"},
		{"commit", "--allow-empty", "--no-gpg-sign", "-m", "init"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

func TestIssueCheckoutCmdCreatesLinearBranch(t *testing.T) {
	useTempGitRepo(t)

	origTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = origTransport }()
	t.Setenv("LINCTL_API_KEY", "test-key")
	viper.Set("plaintext", true)
	viper.Set("json", false)
	resetIssueCommandFlags(t, issueCheckoutCmd, "base")

	var sawID interface{}
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var gqlReq gqlCommandTestRequest
		if err := json.NewDecoder(req.Body).Decode(&gqlReq); err != nil {
			t.Fatalf("decode GraphQL request: %v", err)
		}
		if !strings.Contains(gqlReq.Query, "query Issue(") {
			t.Fatalf("unexpected GraphQL operation: %s", gqlReq.Query)
		}
		sawID = gqlReq.Variables["id"]

		body := `{"data":{"issue":{"id":"i1","identifier":"LIN-123","title":"Fix the thing","branchName":"fix-the-thing-lin-123","url":"https://linear.app/acme/issue/LIN-123/fix-the-thing"}}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	issueCheckoutCmd.Run(issueCheckoutCmd, []string{"https://linear.app/acme/issue/LIN-123/fix-the-thing"})

	if sawID != "LIN-123" {
		t.Fatalf("expected the URL to resolve to LIN-123, got %v", sawID)
	}
	if branch := gitCurrentBranch(); branch != "fix-the-thing-lin-123" {
		t.Fatalf("expected to be on fix-the-thing-lin-123, got %q", branch)
	}
}

func TestIssueCheckoutCmdSwitchesToExistingBranch(t *testing.T) {
	useTempGitRepo(t)

	if out, err := exec.Command("git", "branch", "fix-the-thing-lin-123").CombinedOutput(); err != nil {
		t.Fatalf("git branch: %v\n%s", err, out)
	}

	origTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = origTransport }()
	t.Setenv("LINCTL_API_KEY", "test-key")
	viper.Set("plaintext", true)
	viper.Set("json", false)
	resetIssueCommandFlags(t, issueCheckoutCmd, "base")

	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"data":{"issue":{"id":"i1","identifier":"LIN-123","title":"Fix the thing","branchName":"fix-the-thing-lin-123","url":""}}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	if !gitRefExists("refs/heads/fix-the-thing-lin-123") {
		t.Fatal("expected the branch to exist before checkout")
	}

	issueCheckoutCmd.Run(issueCheckoutCmd, []string{"LIN-123"})

	if branch := gitCurrentBranch(); branch != "fix-the-thing-lin-123" {
		t.Fatalf("expected to be on fix-the-thing-lin-123, got %q", branch)
	}
}

func TestIssueCheckoutCmdRegistered(t *testing.T) {
	for _, command := range issueCmd.Commands() {
		if command.Name() == "checkout" {
			if command.Flags().Lookup("base") == nil {
				t.Fatal("issue checkout is missing --base")
			}
			return
		}
	}
	t.Fatal("issue checkout is not registered under issue")
}
