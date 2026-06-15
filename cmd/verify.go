package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/TeamMavericKX/gitissues/internal/crypto"
	"github.com/TeamMavericKX/gitissues/internal/identity"
	"github.com/TeamMavericKX/gitissues/internal/store"
)

var verifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Walk the org branch and audit every commit's signature",
	Long:  "Loads the org allowlist from _members/ and verifies that every commit on the org branch is signed by an allowlisted SSH key. Exits non-zero if any commit is unsigned, has a bad signature, or is signed by a non-member. Use --genesis to exempt specific known unsigned commits (e.g. the org-bootstrap commit made before signing was wired up).",
	RunE: func(cmd *cobra.Command, args []string) error {
		dir, _ := cmd.Flags().GetString("dir")
		branch, _ := cmd.Flags().GetString("branch")
		membersDir, _ := cmd.Flags().GetString("members-dir")
		genesis, _ := cmd.Flags().GetStringSlice("genesis")
		s, err := store.Open(dir, branch)
		if err != nil {
			return err
		}
		// 1. resolve allowlist from _members/
		r := identity.New(filepath.Join(s.Dir, membersDir), "")
		members, err := r.LoadMembers()
		if err != nil {
			return fmt.Errorf("verify: load members: %w", err)
		}
		allowed := make([]crypto.AllowedMember, 0, len(members))
		for _, m := range members {
			full, err := os.ReadFile(m.Path)
			if err != nil {
				return fmt.Errorf("verify: read %s: %w", m.Path, err)
			}
			allowed = append(allowed, crypto.AllowedMember{
				Login:  m.Login,
				PubKey: m.PublicKey,
				Raw:    string(full),
			})
		}
		fmt.Printf("verify: %d member(s) in allowlist\n", len(allowed))
		if len(genesis) > 0 {
			fmt.Printf("verify: %d genesis commit(s) exempt\n", len(genesis))
		}

		// 2. walk the org branch and verify every commit
		results, err := crypto.VerifyChain(s.Dir, allowed, genesis)
		if err != nil {
			fmt.Println("verify: CHAIN HAS BAD COMMITS:")
			for _, r := range results {
				hash := r.Hash
				if len(hash) > 12 {
					hash = hash[:12]
				}
				signer := r.Signer
				if signer == "" {
					signer = "-"
				}
				fmt.Printf("  %s %-12s %-12s %s\n", hash, r.Trust, signer, r.AuthorMail)
			}
			return err
		}
		fmt.Printf("verify: %d commit(s) clean\n", len(results))
		return nil
	},
}

func init() {
	verifyCmd.Flags().String("dir", ".gitissues", "path to the local meta-repo clone")
	verifyCmd.Flags().String("branch", "refs/issues-org", "branch holding issue data")
	verifyCmd.Flags().String("members-dir", "_members", "path to the _members/ dir inside the clone")
	verifyCmd.Flags().StringSlice("genesis", nil, "commit hashes exempt from signature check (e.g. pre-signing bootstrap commits)")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
