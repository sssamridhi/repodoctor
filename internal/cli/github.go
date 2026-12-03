package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/sssamridhi/repodoctor/internal/github"
	"github.com/sssamridhi/repodoctor/internal/version"
)

type githubOptions struct {
	scanOptions
	ref    string
	apiURL string
}

func newGitHubCommand() *cobra.Command {
	var o githubOptions
	cmd := &cobra.Command{
		Use:   "github owner/repo",
		Short: "Download a GitHub repository and report its health",
		Long: `github downloads a repository's source tarball through the GitHub REST
API, scans it like "scan" does, and adds checks that only GitHub can answer:
archived status, description, default-branch protection and recent activity.

Set GITHUB_TOKEN (or GH_TOKEN) to scan private repositories and to raise the
API rate limit from 60 to 5,000 requests per hour. For GitHub Enterprise,
set --api-url or GITHUB_API_URL.`,
		Example: `  repodoctor github spf13/cobra
  repodoctor github https://github.com/owner/repo --ref v1.2.0
  GITHUB_TOKEN=... repodoctor github my-org/private-repo --format json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := scanContext(cmd, o.scanOptions)
			defer cancel()
			return runGitHub(ctx, cmd, args[0], o)
		},
	}
	addScanFlags(cmd.Flags(), &o.scanOptions)
	cmd.Flags().StringVar(&o.ref, "ref", "", "branch, tag or commit to scan (default: the default branch)")
	cmd.Flags().StringVar(&o.apiURL, "api-url", "", "GitHub API base URL (default: $GITHUB_API_URL or https://api.github.com)")
	return cmd
}

func runGitHub(ctx context.Context, cmd *cobra.Command, repoArg string, o githubOptions) error {
	owner, name, err := github.ParseRepo(repoArg)
	if err != nil {
		return fail(err)
	}
	client := &github.Client{
		BaseURL:   firstNonEmpty(o.apiURL, os.Getenv("GITHUB_API_URL")),
		Token:     firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN")),
		UserAgent: "repodoctor/" + version.Version,
	}
	progress := cmd.ErrOrStderr()
	if o.format != "table" || o.output != "" {
		progress = io.Discard
	}

	meta, err := client.Repository(ctx, owner, name)
	if err != nil {
		return fail(contextError(err, o.timeout))
	}
	ref := o.ref
	if ref == "" {
		ref = meta.DefaultBranch
	}
	meta.Ref = ref

	fmt.Fprintf(progress, "Downloading %s@%s...\n", meta.FullName, ref)
	body, err := client.Tarball(ctx, owner, name, ref)
	if err != nil {
		return fail(fmt.Errorf("download %s@%s: %w", meta.FullName, ref, contextError(err, o.timeout)))
	}
	defer body.Close()

	dir, err := os.MkdirTemp("", "repodoctor-github-*")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	if err := github.Extract(body, dir, github.Limits{}); err != nil {
		return fail(fmt.Errorf("extract %s@%s: %w", meta.FullName, ref, contextError(err, o.timeout)))
	}

	display := meta.URL
	if display == "" {
		display = "github.com/" + meta.FullName
	}
	return runScan(ctx, cmd, o.scanOptions, target{root: dir, display: display + "@" + ref, remote: meta, key: remoteKey(meta.FullName)})
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
