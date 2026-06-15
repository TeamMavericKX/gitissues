package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/TeamMavericKX/gitissues/internal/store"
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Fetch from all configured mirrors and fast-forward the local org branch",
	Long:  "Runs `git fetch <remote> <branch>` for every configured remote, then attempts a fast-forward merge into the local org branch. Mirrors are linear by design, so a non-ff merge is reported and skipped.",
	RunE: func(cmd *cobra.Command, args []string) error {
		dir, _ := cmd.Flags().GetString("dir")
		branch, _ := cmd.Flags().GetString("branch")
		s, err := store.Open(dir, branch)
		if err != nil {
			return err
		}
		remotes, err := s.ListRemotes()
		if err != nil {
			return err
		}
		if len(remotes) == 0 {
			fmt.Println("sync: no remotes configured — try `gitissues mirror add <name> <url>`")
			return nil
		}
		ok, err := s.Sync(remotes)
		if err != nil {
			fmt.Printf("sync: partial success: fetched %v\n", ok)
			return err
		}
		fmt.Printf("sync: ok, fetched from %v\n", ok)
		return nil
	},
}

var mirrorCmd = &cobra.Command{
	Use:   "mirror",
	Short: "Manage mirror remotes (add / remove / list)",
}

var mirrorAddCmd = &cobra.Command{
	Use:   "add <name> <url>",
	Short: "Add a remote and fetch the org branch from it",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		dir, _ := cmd.Flags().GetString("dir")
		branch, _ := cmd.Flags().GetString("branch")
		s, err := store.Open(dir, branch)
		if err != nil {
			return err
		}
		if err := s.AddRemote(args[0], args[1]); err != nil {
			return err
		}
		fmt.Printf("mirror: added %s -> %s\n", args[0], args[1])
		return nil
	},
}

var mirrorListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured mirror remotes",
	RunE: func(cmd *cobra.Command, args []string) error {
		dir, _ := cmd.Flags().GetString("dir")
		branch, _ := cmd.Flags().GetString("branch")
		s, err := store.Open(dir, branch)
		if err != nil {
			return err
		}
		rs, err := s.ListRemotes()
		if err != nil {
			return err
		}
		for _, r := range rs {
			fmt.Println(r)
		}
		return nil
	},
}

func init() {
	mirrorCmd.AddCommand(mirrorAddCmd)
	mirrorCmd.AddCommand(mirrorListCmd)
	syncCmd.Flags().String("dir", ".gitissues", "path to the local meta-repo clone")
	syncCmd.Flags().String("branch", "refs/issues-org", "branch holding issue data")
	mirrorCmd.PersistentFlags().String("dir", ".gitissues", "path to the local meta-repo clone")
	mirrorCmd.PersistentFlags().String("branch", "refs/issues-org", "branch holding issue data")
}
