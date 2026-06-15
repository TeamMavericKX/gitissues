package cmd

import (
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/TeamMavericKX/gitissues/internal/issue"
	"github.com/TeamMavericKX/gitissues/internal/store"
	"github.com/TeamMavericKX/gitissues/internal/tui"
)

var (
	storeDir     string
	storeBranch  string
	authorName   string
	authorEmail  string
	signingKey   string
	gitUserName  string
	gitUserEmail string
)

func openStore() (*store.Store, error) {
	if storeDir == "" {
		storeDir = ".gitissues"
	}
	s, err := store.Open(storeDir, storeBranch)
	if err != nil {
		return nil, err
	}
	if err := s.EnsureBranch(); err != nil {
		return nil, fmt.Errorf("ensure branch: %w", err)
	}
	if authorName == "" {
		authorName = "10xdev4u-alt"
	}
	if authorEmail == "" {
		authorEmail = "10xdev4u@gmail.com"
	}
	if gitUserName == "" {
		gitUserName = authorName
	}
	if gitUserEmail == "" {
		gitUserEmail = authorEmail
	}
	s.SetIdentity(gitUserName, gitUserEmail, signingKey)
	return s, nil
}

var newCmd = &cobra.Command{
	Use:   "new",
	Short: "Create a new issue",
	Long: `Creates an issue.toml + state file under <repo>/<id>-<slug>/, then
commits a single signed commit on the org branch. --repo and --title are
required; --body, --labels, --assignees are optional.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		repo, _ := cmd.Flags().GetString("repo")
		title, _ := cmd.Flags().GetString("title")
		body, _ := cmd.Flags().GetString("body")
		id, _ := cmd.Flags().GetString("id")
		labels, _ := cmd.Flags().GetStringSlice("labels")
		assignees, _ := cmd.Flags().GetStringSlice("assignees")

		if repo == "" {
			return fmt.Errorf("new: --repo is required")
		}
		if title == "" {
			return fmt.Errorf("new: --title is required")
		}
		if id == "" {
			id = fmt.Sprintf("%s-%d", repo, time.Now().Unix())
		}
		s, err := openStore()
		if err != nil {
			return err
		}
		iss := issue.Issue{
			ID:        id,
			Repo:      repo,
			Title:     title,
			Body:      body,
			Author:    authorName,
			Labels:    labels,
			Assignees: assignees,
			CreatedAt: time.Now().UTC(),
		}
		dir, err := s.PutIssue(iss)
		if err != nil {
			return err
		}
		rel, _ := filepathRel(s.Dir, dir)
		msg := fmt.Sprintf("new: %s %s", iss.ID, slugShort(iss.Title))
		hash, err := s.Commit(msg)
		if err != nil {
			return err
		}
		fmt.Printf("created: %s\n", rel)
		fmt.Printf("commit:  %s\n", hash)
		fmt.Printf("id:      %s\n", iss.ID)
		return nil
	},
}

var listTUI bool

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List issues on the org branch",
	Long:  "Walks the working tree and prints every issue.toml with id, repo, title, and state. Pass --tui to launch the interactive browser (j/k to move, enter to open).",
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		issues, err := s.ListIssues()
		if err != nil {
			return err
		}
		if len(issues) == 0 {
			fmt.Println("no issues yet — try `gitissues new`")
			return nil
		}
		rows := make([]tui.Row, 0, len(issues))
		for _, iss := range issues {
			_, _, st, err := s.LoadIssue(iss.ID)
			if err != nil {
				st = issue.StateOpen
			}
			if st == "" {
				st = issue.StateOpen
			}
			rows = append(rows, tui.Row{
				ID:     iss.ID,
				Repo:   iss.Repo,
				Title:  iss.Title,
				State:  string(st),
				Author: iss.Author,
			})
		}
		if !listTUI {
			fmt.Printf("%-30s %-20s %-10s %s\n", "ID", "REPO", "STATE", "TITLE")
			for _, r := range rows {
				fmt.Printf("%-30s %-20s %-10s %s\n", r.ID, r.Repo, r.State, r.Title)
			}
			return nil
		}
		// TUI: launch the list, and on enter render the detail in a
		// second tea program. (Two programs, one per view, is the
		// simplest way to keep the models self-contained.)
		styles := tui.DefaultStyles()
		for {
			sel, err := tui.RunList(rows, func(id string) tea.Cmd { return tea.Quit })
			if err != nil {
				return err
			}
			if sel == "" {
				return nil
			}
			// Find the matching row to seed the detail view.
			var row tui.Row
			for _, r := range rows {
				if r.ID == sel {
					row = r
					break
				}
			}
			load := func(id string) (string, []string, error) {
				iss, comments, _, err := s.LoadIssue(id)
				if err != nil {
					return "", nil, err
				}
				bodies := make([]string, 0, len(comments))
				for _, c := range comments {
					bodies = append(bodies, fmt.Sprintf("%s @ %s\n%s", c.Author, c.CreatedAt.Format(time.RFC3339), c.Body))
				}
				return iss.Body, bodies, nil
			}
			dm := tui.NewDetail(row.ID, row.Title, row.State, row.Author, "", load, styles)
			p := tea.NewProgram(dm)
			final, err := p.Run()
			if err != nil {
				return err
			}
			if m, ok := final.(tui.DetailModel); ok {
				if m.Back() {
					continue
				}
				return nil
			}
		}
	},
}

var showCmd = &cobra.Command{
	Use:   "show <id>",
	Short: "Show the issue, its comments, and its state",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		iss, comments, st, err := s.LoadIssue(args[0])
		if err != nil {
			return err
		}
		fmt.Printf("# %s — %s\n", iss.ID, iss.Title)
		fmt.Printf("repo:    %s\n", iss.Repo)
		fmt.Printf("state:   %s\n", st)
		fmt.Printf("author:  %s\n", iss.Author)
		fmt.Printf("created: %s\n", iss.CreatedAt.Format(time.RFC3339))
		if len(iss.Labels) > 0 {
			fmt.Printf("labels:  %v\n", iss.Labels)
		}
		if len(iss.Assignees) > 0 {
			fmt.Printf("assignees: %v\n", iss.Assignees)
		}
		fmt.Println()
		if iss.Body != "" {
			fmt.Println(iss.Body)
			fmt.Println()
		}
		for _, c := range comments {
			fmt.Printf("## %s — %s @ %s\n", c.ID, c.Author, c.CreatedAt.Format(time.RFC3339))
			fmt.Println(c.Body)
			fmt.Println()
		}
		return nil
	},
}

var commentCmd = &cobra.Command{
	Use:   "comment <id>",
	Short: "Append a comment to an issue",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body, _ := cmd.Flags().GetString("body")
		if body == "" {
			return fmt.Errorf("comment: --body is required")
		}
		s, err := openStore()
		if err != nil {
			return err
		}
		c := issue.Comment{
			IssueID:   args[0],
			Author:    authorName,
			Body:      body,
			CreatedAt: time.Now().UTC(),
		}
		path, err := s.PutComment(c)
		if err != nil {
			return err
		}
		rel, _ := filepathRel(s.Dir, path)
		msg := fmt.Sprintf("comment: %s c%04d", c.IssueID, currentSeqFromPath(path))
		hash, err := s.Commit(msg)
		if err != nil {
			return err
		}
		fmt.Printf("commented: %s\n", rel)
		fmt.Printf("commit:    %s\n", hash)
		return nil
	},
}

var closeCmd = &cobra.Command{
	Use:   "close <id>",
	Short: "Mark an issue as closed",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return err
		}
		if err := s.SetState(args[0], issue.StateClosed); err != nil {
			return err
		}
		hash, err := s.Commit(fmt.Sprintf("close: %s", args[0]))
		if err != nil {
			return err
		}
		fmt.Printf("closed:   %s\n", args[0])
		fmt.Printf("commit:   %s\n", hash)
		return nil
	},
}

func init() {
	// Global flags for read/write commands.
	for _, c := range []*cobra.Command{newCmd, listCmd, showCmd, commentCmd, closeCmd} {
		c.Flags().StringVar(&storeDir, "dir", ".gitissues", "path to the local meta-repo clone")
		c.Flags().StringVar(&storeBranch, "branch", "refs/issues-org", "branch holding issue data")
		c.Flags().StringVar(&authorName, "author", "10xdev4u-alt", "author login (issue author)")
		c.Flags().StringVar(&authorEmail, "email", "10xdev4u@gmail.com", "author email (for git commits)")
		c.Flags().StringVar(&signingKey, "signing-key", "", "path to SSH private key used for commit -S (default: use loaded ssh-agent key)")
		c.Flags().StringVar(&gitUserName, "git-name", "", "override git committer name")
		c.Flags().StringVar(&gitUserEmail, "git-email", "", "override git committer email")
	}

	newCmd.Flags().String("repo", "", "repository this issue belongs to (required)")
	newCmd.Flags().String("title", "", "issue title (required)")
	newCmd.Flags().String("body", "", "issue body (markdown)")
	newCmd.Flags().String("id", "", "explicit issue id (default: <repo>-<unix-ts>)")
	newCmd.Flags().StringSlice("labels", nil, "labels (comma-separated)")
	newCmd.Flags().StringSlice("assignees", nil, "assignee logins (comma-separated)")

	listCmd.Flags().BoolVar(&listTUI, "tui", false, "launch the interactive browser")

	commentCmd.Flags().String("body", "", "comment body (required)")

	_ = os.Getenv // keep import used in some build configs
}

func filepathRel(base, target string) (string, error) {
	// local helper so we don't add a top-level import for path/filepath
	// in scaffold.go (kept here for cohesion).
	return relPath(base, target)
}

func slugShort(t string) string {
	if len(t) > 50 {
		return t[:50]
	}
	return t
}

func currentSeqFromPath(p string) int {
	// expects ".../comments/0042.toml"
	base := p
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			base = p[i+1:]
			break
		}
	}
	base = trimExt(base)
	n := 0
	for _, c := range base {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func trimExt(s string) string {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return s[:i]
		}
	}
	return s
}

func relPath(base, target string) (string, error) {
	// Tiny path/filepath replacement: use the stdlib by deferring once
	// at first call so we don't cycle on imports.
	return stdRel(base, target)
}
