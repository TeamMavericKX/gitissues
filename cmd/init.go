package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/TeamMavericKX/gitissues/internal/tenant"
)

var (
	initOrg    string
	initDir    string
	initBranch string
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Clone the org meta-repo and prepare a local working clone",
	Long: `Clones <org>/.gitissues into --dir, checks out the org branch, and
writes a local config. The clone is the file-backed store for all subsequent
gitissues operations in this workspace.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if initDir == "" {
			initDir = filepath.Join(".", ".gitissues")
		}
		if _, err := os.Stat(initDir); err == nil {
			return fmt.Errorf("init: %s already exists; remove it or pass --dir to a new path", initDir)
		}
		url := fmt.Sprintf("https://github.com/%s/.gitissues.git", initOrg)
		fmt.Printf("init: cloning %s (branch %s) into %s\n", url, shortBranch(initBranch), initDir)
		if err := runGit("", "clone", "--branch", shortBranch(initBranch), url, initDir); err != nil {
			return fmt.Errorf("init: clone failed: %w", err)
		}
		// The clone is already on the right branch; just make sure a
		// local tracking ref is in place. This is idempotent.
		if err := runGit(initDir, "checkout", shortBranch(initBranch)); err != nil {
			return fmt.Errorf("init: checkout: %w", err)
		}
		cfg, err := tenant.Load(filepath.Join(initDir, "_config.toml"))
		if err != nil {
			fmt.Printf("init: warning: could not load _config.toml: %v\n", err)
		} else {
			fmt.Printf("init: org=%s branch=%s schema=%d\n", cfg.Org, cfg.DefaultBranch, cfg.SchemaVersion)
		}
		fmt.Println("init: ready. run `gitissues whoami` next.")
		return nil
	},
}

func init() {
	initCmd.Flags().StringVar(&initOrg, "org", "TeamMavericKX", "GitHub org that owns the .gitissues meta-repo")
	initCmd.Flags().StringVar(&initDir, "dir", "", "local directory to clone into (default: ./.gitissues)")
	initCmd.Flags().StringVar(&initBranch, "branch", "refs/issues-org", "branch holding issue data")
}

func shortBranch(b string) string {
	if len(b) > 5 && b[:5] == "refs/" {
		// refs/issues-org -> issues-org
		return b[5:]
	}
	return b
}
