package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/TeamMavericKX/gitissues/internal/identity"
)

var (
	whoamiDir        string
	whoamiMembersDir string
	whoamiKeyPath    string
)

var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Resolve current SSH identity against the org allowlist",
	Long:  "Reads the local SSH public key (default: probes ~/.ssh/) and matches it against the _members/ allowlist in the meta-repo clone. Prints the resolved GH login or an error if the key is not enrolled.",
	RunE: func(cmd *cobra.Command, args []string) error {
		// If --dir is set, join it with --members-dir so the user can
		// point at the clone root rather than spelling out _members/.
		membersDir := whoamiMembersDir
		if whoamiDir != "" {
			membersDir = filepath.Join(whoamiDir, whoamiMembersDir)
		}
		r := identity.New(membersDir, whoamiKeyPath)
		m, err := r.Whoami()
		if err != nil {
			if err == identity.ErrNotMember {
				cmd.Printf("key:   %s\n", m.Path)
				cmd.Printf("fpr:   %s\n", m.FPR)
				cmd.Println("login: <not in allowlist>")
				cmd.Println("hint:  add your key to _members/<your-gh-login>.pub on the org branch, push, then retry")
				return fmt.Errorf("whoami: %w", err)
			}
			return err
		}
		cmd.Printf("login: %s\n", m.Login)
		cmd.Printf("key:   %s\n", m.Path)
		cmd.Printf("fpr:   %s\n", m.FPR)
		return nil
	},
}

func init() {
	whoamiCmd.Flags().StringVar(&whoamiDir, "dir", "", "path to the local meta-repo clone (default: CWD)")
	whoamiCmd.Flags().StringVar(&whoamiMembersDir, "members-dir", "_members", "path to the _members/ directory inside the meta-repo clone (joined to --dir when set)")
	whoamiCmd.Flags().StringVar(&whoamiKeyPath, "key", "", "explicit path to an SSH public key (default: probe ~/.ssh/)")
}
