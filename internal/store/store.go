// Package store is the file-system-and-git layer for the org branch.
//
// All writes are: marshal TOML → write a file → `git add` → `git commit -S`.
// The store does not call out to network — sync is the caller's job.
// We shell out to `git` rather than use go-git because we need full control
// over SSH signing, the gpgsig format, and the working-tree layout that
// `git commit` produces.
package store

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/TeamMavericKX/gitissues/internal/issue"
)

// Store is a handle to a local clone of the org meta-repo.
type Store struct {
	Dir          string // path to the clone root
	Branch       string // e.g. "refs/issues-org"
	GitUserName  string
	GitUserEmail string
	SigningKey   string // SSH key path used for commit -S; empty = default
}

// Open validates the clone is real and on the right branch. It does not
// touch the network.
func Open(dir, branch string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("store: dir is required")
	}
	if branch == "" {
		branch = "refs/heads/issues-org"
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return nil, fmt.Errorf("store: %s is not a git repo", dir)
	}
	return &Store{Dir: dir, Branch: branch}, nil
}

// SetIdentity configures the per-commit author + signing key.
// Pass empty SigningKey to use whatever the system ssh-agent / keychain
// already has loaded.
func (s *Store) SetIdentity(name, email, signingKey string) {
	s.GitUserName = name
	s.GitUserEmail = email
	s.SigningKey = signingKey
}

// EnsureBranch makes sure the local org branch exists and is checked out.
// Resolves s.Branch (e.g. "refs/issues-org") to a concrete local name
// ("issues-org") and is idempotent: re-running is a no-op once on that
// branch. Falls back to a fresh orphan only if the remote has no branch
// either (i.e. a brand-new empty clone).
func (s *Store) EnsureBranch() error {
	local := s.LocalBranchName()
	// Case 1: local branch already exists — just check it out.
	if _, err := s.run("rev-parse", "--verify", "--quiet", "refs/heads/"+local); err == nil {
		if err := s.runVoid("checkout", local); err != nil {
			return err
		}
		s.Branch = "refs/heads/" + local
		return nil
	}
	// Case 2: origin has the branch — create a local tracking branch.
	if _, err := s.run("rev-parse", "--verify", "--quiet", s.BranchOrigin()); err == nil {
		if _, err := s.run("checkout", "-b", local, s.BranchOrigin()); err != nil {
			return err
		}
		s.Branch = "refs/heads/" + local
		return nil
	}
	// Case 3: nothing on the remote — create an empty orphan branch.
	if _, err := s.run("checkout", "--orphan", local); err != nil {
		return err
	}
	if _, err := s.run("rm", "-rf", "--quiet", "."); err != nil {
		_ = err // fine on a fresh orphan
	}
	s.Branch = "refs/heads/" + local
	return nil
}

// LocalBranchName returns the short branch name (e.g. "issues-org") for
// the org branch, regardless of whether s.Branch uses the "refs/" prefix.
func (s *Store) LocalBranchName() string {
	b := s.Branch
	if strings.HasPrefix(b, "refs/heads/") {
		return strings.TrimPrefix(b, "refs/heads/")
	}
	if strings.HasPrefix(b, "refs/") {
		return strings.TrimPrefix(b, "refs/")
	}
	return b
}

func (s *Store) BranchOrigin() string {
	short := s.LocalBranchName()
	return "refs/remotes/origin/" + short
}

// PutIssue writes issue.toml and a default `state` file under
// <repo>/<id>-<slug>/. Returns the directory created.
func (s *Store) PutIssue(iss issue.Issue) (string, error) {
	if err := iss.Validate(); err != nil {
		return "", err
	}
	dir := s.issueDir(iss.Repo, iss.ID, SlugOf(iss.Title))
	if err := os.MkdirAll(filepath.Join(dir, "comments"), 0o755); err != nil {
		return "", err
	}
	if err := writeTOML(filepath.Join(dir, "issue.toml"), &iss); err != nil {
		return "", err
	}
	st := issue.StateOpen
	if err := os.WriteFile(filepath.Join(dir, "state"), []byte(st+"\n"), 0o644); err != nil {
		return "", err
	}
	return dir, nil
}

// PutComment appends a comment to an existing issue. The sequence number is
// derived from the number of existing comments in comments/.
func (s *Store) PutComment(c issue.Comment) (string, error) {
	// Derive the issue-dir + sequence BEFORE validating: the validator
	// requires c.ID, and the ID is "<issueID>-c<seq>" where seq depends
	// on what's already on disk.
	dir, err := s.findIssueDir(c.IssueID)
	if err != nil {
		return "", err
	}
	seq, err := s.nextCommentSeq(dir)
	if err != nil {
		return "", err
	}
	c.ID = fmt.Sprintf("%s-c%04d", c.IssueID, seq)
	if err := c.Validate(); err != nil {
		return "", err
	}
	if err := writeTOML(filepath.Join(dir, "comments", fmt.Sprintf("%04d.toml", seq)), &c); err != nil {
		return "", err
	}
	return filepath.Join(dir, "comments", fmt.Sprintf("%04d.toml", seq)), nil
}

// SetState rewrites the `state` file for the given issue.
func (s *Store) SetState(issueID string, st issue.State) error {
	if st != issue.StateOpen && st != issue.StateClosed {
		return fmt.Errorf("store: invalid state %q", st)
	}
	dir, err := s.findIssueDir(issueID)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "state"), []byte(string(st)+"\n"), 0o644)
}

// ListIssues walks the working tree and returns one Issue per directory that
// contains an issue.toml. Sorted by ID for stable output.
func (s *Store) ListIssues() ([]issue.Issue, error) {
	root := s.Dir
	var out []issue.Issue
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			// Skip the .git dir.
			if info != nil && info.IsDir() && filepath.Base(path) == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		if info.IsDir() {
			return nil
		}
		if filepath.Base(path) != "issue.toml" {
			return nil
		}
		var iss issue.Issue
		if _, err := toml.DecodeFile(path, &iss); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		// Try to read the state file alongside.
		stBytes, err := os.ReadFile(filepath.Join(filepath.Dir(path), "state"))
		if err == nil {
			_ = stBytes // state is in state file; could populate struct
		}
		out = append(out, iss)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// LoadIssue returns the issue, all comments, and the current state for a
// given issue ID.
func (s *Store) LoadIssue(id string) (issue.Issue, []issue.Comment, issue.State, error) {
	dir, err := s.findIssueDir(id)
	if err != nil {
		return issue.Issue{}, nil, "", err
	}
	var iss issue.Issue
	if _, err := toml.DecodeFile(filepath.Join(dir, "issue.toml"), &iss); err != nil {
		return issue.Issue{}, nil, "", fmt.Errorf("decode issue: %w", err)
	}
	var comments []issue.Comment
	entries, err := os.ReadDir(filepath.Join(dir, "comments"))
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
				continue
			}
			var c issue.Comment
			if _, err := toml.DecodeFile(filepath.Join(dir, "comments", e.Name()), &c); err != nil {
				return iss, nil, "", fmt.Errorf("decode comment %s: %w", e.Name(), err)
			}
			comments = append(comments, c)
		}
		sort.Slice(comments, func(i, j int) bool { return comments[i].ID < comments[j].ID })
	}
	stateBytes, err := os.ReadFile(filepath.Join(dir, "state"))
	state := issue.StateOpen
	if err == nil {
		state = issue.State(strings.TrimSpace(string(stateBytes)))
	}
	return iss, comments, state, nil
}

// Commit stages everything under <repo>/<issue-dir>/ and signs a commit.
// The commit message is single-line conventional: e.g. "new: job-raft-0042 ...".
// Signing is forced to SSH via `-c gpg.format=ssh` and the (optional) key
// is passed via `-c user.signingkey=...` so git derives the matching
// private key from ssh-agent / ~/.ssh/.
func (s *Store) Commit(message string) (string, error) {
	if !looksLikeSingleLine(message) {
		return "", fmt.Errorf("store: commit message must be single line (got %q)", message)
	}
	if _, err := s.run("add", "-A"); err != nil {
		return "", err
	}
	args := []string{
		"-c", "gpg.format=ssh",
		"commit",
		"-m", message,
		"--no-verify",
		"-S",
	}
	if s.SigningKey != "" {
		// Prepend another -c so user.signingkey is set for this commit only.
		args = append([]string{"-c", "user.signingkey=" + s.SigningKey}, args...)
	}
	if s.GitUserName != "" {
		args = append(args, "--author", fmt.Sprintf("%s <%s>", s.GitUserName, s.GitUserEmail))
	}
	if s.GitUserEmail != "" {
		_ = s // env vars handled in run
	}
	if err := s.runWithEnv(args, map[string]string{
		"GIT_AUTHOR_NAME":     s.GitUserName,
		"GIT_AUTHOR_EMAIL":    s.GitUserEmail,
		"GIT_COMMITTER_NAME":  s.GitUserName,
		"GIT_COMMITTER_EMAIL": s.GitUserEmail,
		"GIT_SSH_COMMAND":     sshCommand(s.SigningKey),
	}); err != nil {
		return "", err
	}
	out, err := s.run("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Sync runs `git fetch` for each remote and fast-forwards the org branch.
// Returns the set of remotes that fetched successfully.
func (s *Store) Sync(remotes []string) ([]string, error) {
	// The refspec we fetch by is the short branch name (e.g. "issues-org"),
	// not the full "refs/heads/issues-org". Git accepts both, but
	// "issues-org" is what `git clone --branch` and the remote advertise.
	fetchRef := s.LocalBranchName()
	var ok []string
	for _, r := range remotes {
		if r == "" {
			continue
		}
		if _, err := s.run("fetch", r, fetchRef); err != nil {
			return ok, fmt.Errorf("fetch %s: %w", r, err)
		}
		ok = append(ok, r)
	}
	// Fast-forward our local branch to the most recent fetched tip.
	tip, err := s.run("rev-parse", "--verify", s.BranchOrigin())
	if err == nil {
		if _, err := s.run("merge", "--ff-only", strings.TrimSpace(tip)); err != nil {
			return ok, fmt.Errorf("ff-only merge: %w", err)
		}
	}
	return ok, nil
}

// AddRemote is a thin wrapper used by `gitissues mirror add`.
func (s *Store) AddRemote(name, url string) error {
	if name == "" || url == "" {
		return errors.New("store: remote name and url are required")
	}
	if _, err := s.run("remote", "add", name, url); err != nil {
		// If it already exists, fall back to set-url.
		if _, err2 := s.run("remote", "set-url", name, url); err2 != nil {
			return err
		}
	}
	return nil
}

// ListRemotes returns the names of configured git remotes.
func (s *Store) ListRemotes() ([]string, error) {
	out, err := s.run("remote")
	if err != nil {
		return nil, err
	}
	return splitNonEmpty(out), nil
}

// ---- helpers ----

func (s *Store) run(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = s.Dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func (s *Store) runVoid(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = s.Dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
func (s *Store) runWithEnv(args []string, env map[string]string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = s.Dir
	cmd.Env = os.Environ()
	for k, v := range env {
		if v == "" {
			continue
		}
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// issueDir returns the absolute path of the issue directory.
func (s *Store) issueDir(repo, id, slug string) string {
	return filepath.Join(s.Dir, repo, fmt.Sprintf("%s-%s", id, slug))
}

// SlugOf is exported so callers can compute a slug without importing the
// issue package twice.
func SlugOf(t string) string { return issue.Slug(t) }

func (s *Store) findIssueDir(id string) (string, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return "", err
	}
	prefix := id + "-"
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, prefix) {
			return filepath.Join(s.Dir, name), nil
		}
	}
	// Recurse one level into repos.
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), "_") || e.Name() == ".git" {
			continue
		}
		sub, err := os.ReadDir(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			continue
		}
		for _, se := range sub {
			if se.IsDir() && strings.HasPrefix(se.Name(), prefix) {
				return filepath.Join(s.Dir, e.Name(), se.Name()), nil
			}
		}
	}
	return "", fmt.Errorf("store: issue %q not found", id)
}

func (s *Store) nextCommentSeq(dir string) (int, error) {
	cd := filepath.Join(dir, "comments")
	if err := os.MkdirAll(cd, 0o755); err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(cd)
	if err != nil {
		return 0, err
	}
	max := 0
	for _, e := range entries {
		n := strings.TrimSuffix(e.Name(), ".toml")
		v, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		if v > max {
			max = v
		}
	}
	return max + 1, nil
}

func writeTOML(path string, v any) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := toml.NewEncoder(f)
	enc.Indent = ""
	return enc.Encode(v)
}

func sshCommand(keyPath string) string {
	if keyPath == "" {
		return ""
	}
	return fmt.Sprintf("ssh -i %s -o IdentitiesOnly=yes", keyPath)
}

func looksLikeSingleLine(s string) bool {
	return !strings.ContainsAny(s, "\r\n")
}

// NowFunc is overridable for tests; default to time.Now.UTC.
var NowFunc = func() time.Time { return time.Now().UTC() }

func splitNonEmpty(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}
