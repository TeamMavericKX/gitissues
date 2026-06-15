// Integration test for store: drives the full PutIssue → Commit → PutComment
// → SetState → LoadIssue → ListIssues cycle against a real local git repo
// (no network). Uses an in-test ssh signing key generated on the fly via
// GIT_SSH_COMMAND + ssh-keygen so we don't depend on the host's real
// ~/.ssh/google_compute_engine.
package store

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TeamMavericKX/gitissues/internal/issue"
	"golang.org/x/crypto/ssh"
)

// makeTestSigningKey writes an ed25519 keypair to dir, returns the public
// key path and the private key path. Generated key is registered as an
// allowed signer so `git verify-commit` accepts it.
func makeTestSigningKey(t *testing.T, dir string) (pubPath, privPath string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	privPath = filepath.Join(dir, "id_ed25519")
	pemBlock, err := ssh.MarshalPrivateKey(priv, "gitissues-test")
	if err != nil {
		t.Fatal(err)
	}
	pemData := pem.EncodeToMemory(pemBlock)
	if err := os.WriteFile(privPath, pemData, 0o600); err != nil {
		t.Fatal(err)
	}
	pubPath = filepath.Join(dir, "id_ed25519.pub")
	pubLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk))) + " test\n"
	if err := os.WriteFile(pubPath, []byte(pubLine), 0o644); err != nil {
		t.Fatal(err)
	}
	return pubPath, privPath
}

func mustRun(t *testing.T, dir, env string, args ...string) {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	if env != "" {
		cmd.Env = append(os.Environ(), env)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// initTestStore creates a fresh git repo in a temp dir with an org branch
// already checked out and an in-test signing key configured.
func initTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	mustRun(t, root, "", "git", "init", "-q", "-b", "main", root)
	mustRun(t, root, "", "git", "config", "user.name", "gitissues-test")
	mustRun(t, root, "", "git", "config", "user.email", "test@gitissues")
	mustRun(t, root, "", "git", "config", "commit.gpgsign", "true")
	mustRun(t, root, "", "git", "config", "gpg.format", "ssh")

	keyDir := t.TempDir()
	pubPath, privPath := makeTestSigningKey(t, keyDir)
	mustRun(t, root, "", "git", "config", "user.signingkey", privPath)

	// Build the allowed signers file and point git at it so any commits
	// we make are accepted by `git verify-commit` later.
	signersFile := filepath.Join(t.TempDir(), "allowed_signers")
	// Format: principal keytype base64 [comment]
	pubLine := strings.TrimSpace(strings.SplitAfter(readFile(t, pubPath), "\n")[0])
	signersLine := "gitissues-test " + pubLine + "\n"
	if err := os.WriteFile(signersFile, []byte(signersLine), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "", "git", "config", "gpg.ssh.allowedSignersFile", signersFile)

	s, err := Open(root, "refs/heads/issues-org")
	if err != nil {
		t.Fatal(err)
	}
	s.SetIdentity("gitissues-test", "test@gitissues", privPath)
	if err := s.EnsureBranch(); err != nil {
		t.Fatal(err)
	}
	return s, keyDir
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestIntegration_FullLifecycle(t *testing.T) {
	s, _ := initTestStore(t)
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)

	iss := issue.Issue{
		ID:        "job-raft-0042",
		Repo:      "job-raft",
		Title:     "Wire the verification chain",
		Body:      "Long body that does not matter for this test.",
		Author:    "gitissues-test",
		Labels:    []string{"security", "core"},
		Assignees: []string{"alice"},
		CreatedAt: now,
	}
	dir, err := s.PutIssue(iss)
	if err != nil {
		t.Fatalf("PutIssue: %v", err)
	}
	// The directory layout: <root>/<repo>/<id>-<slug>/
	if !strings.HasSuffix(dir, filepath.Join("job-raft", "job-raft-0042-wire-the-verification-chain")) {
		t.Errorf("dir = %q, want suffix .../job-raft/job-raft-0042-wire-the-verification-chain", dir)
	}
	// issue.toml + state file + comments/ dir exist
	for _, want := range []string{"issue.toml", "state", "comments"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("missing %s: %v", want, err)
		}
	}
	// state defaults to "open"
	if got, _ := os.ReadFile(filepath.Join(dir, "state")); strings.TrimSpace(string(got)) != "open" {
		t.Errorf("state = %q, want open", got)
	}

	// Commit the new issue. This signs with our test ed25519 key.
	sha, err := s.Commit("new: job-raft-0042 add wire the verification chain")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if len(sha) != 40 {
		t.Errorf("sha = %q, want 40 hex chars", sha)
	}

	// Append a comment.
	c := issue.Comment{
		IssueID:   "job-raft-0042",
		Author:    "gitissues-test",
		Body:      "I think this needs a genesis exemption.",
		CreatedAt: now.Add(time.Minute),
	}
	commentPath, err := s.PutComment(c)
	if err != nil {
		t.Fatalf("PutComment: %v", err)
	}
	if !strings.HasSuffix(commentPath, "comments/0001.toml") {
		t.Errorf("comment path = %q, want suffix 0001.toml", commentPath)
	}
	if _, err := s.Commit("comment: job-raft-0042 first reply"); err != nil {
		t.Fatalf("Commit (comment): %v", err)
	}

	// Add a second comment — seq should be 0002.
	c2 := issue.Comment{
		IssueID:   "job-raft-0042",
		Author:    "gitissues-test",
		Body:      "And a second one.",
		CreatedAt: now.Add(2 * time.Minute),
	}
	commentPath2, err := s.PutComment(c2)
	if err != nil {
		t.Fatalf("PutComment 2: %v", err)
	}
	if !strings.HasSuffix(commentPath2, "comments/0002.toml") {
		t.Errorf("comment path 2 = %q, want suffix 0002.toml", commentPath2)
	}

	// Close the issue.
	if err := s.SetState("job-raft-0042", issue.StateClosed); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if _, err := s.Commit("close: job-raft-0042 resolved"); err != nil {
		t.Fatalf("Commit (close): %v", err)
	}

	// LoadIssue should round-trip the issue and both comments.
	got, comments, state, err := s.LoadIssue("job-raft-0042")
	if err != nil {
		t.Fatalf("LoadIssue: %v", err)
	}
	if got.ID != "job-raft-0042" {
		t.Errorf("ID = %q", got.ID)
	}
	if state != issue.StateClosed {
		t.Errorf("state = %q, want closed", state)
	}
	if len(comments) != 2 {
		t.Fatalf("len(comments) = %d, want 2", len(comments))
	}
	if comments[0].ID != "job-raft-0042-c0001" {
		t.Errorf("comments[0].ID = %q", comments[0].ID)
	}
	if comments[1].ID != "job-raft-0042-c0002" {
		t.Errorf("comments[1].ID = %q", comments[1].ID)
	}

	// ListIssues should find the one we created.
	all, err := s.ListIssues()
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(all) != 1 || all[0].ID != "job-raft-0042" {
		t.Errorf("ListIssues = %+v, want one job-raft-0042", all)
	}
}

func TestIntegration_PutIssue_RejectsInvalid(t *testing.T) {
	s, _ := initTestStore(t)
	bad := issue.Issue{
		ID:     "BAD ID", // uppercase + space — fails validID
		Repo:   "job-raft",
		Title:  "x",
		Author: "gitissues-test",
	}
	if _, err := s.PutIssue(bad); err == nil {
		t.Fatal("want validation error, got nil")
	}
}

func TestIntegration_FindIssueDir_Missing(t *testing.T) {
	s, _ := initTestStore(t)
	if err := s.SetState("does-not-exist", issue.StateClosed); err == nil {
		t.Fatal("want error for missing issue, got nil")
	}
}

func TestIntegration_PutComment_UnknownIssue(t *testing.T) {
	s, _ := initTestStore(t)
	c := issue.Comment{
		IssueID:   "ghost-0001",
		Author:    "gitissues-test",
		Body:      "hi",
		CreatedAt: time.Now().UTC(),
	}
	if _, err := s.PutComment(c); err == nil {
		t.Fatal("want error for unknown issue, got nil")
	}
}

func TestIntegration_Commit_RejectsMultiline(t *testing.T) {
	s, _ := initTestStore(t)
	// Need a working-tree change so commit doesn't no-op.
	if err := os.WriteFile(filepath.Join(s.Dir, "marker"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit("first\nsecond"); err == nil {
		t.Fatal("want error for multi-line commit, got nil")
	}
}

func TestIntegration_EnsureBranch_Idempotent(t *testing.T) {
	s, _ := initTestStore(t)
	// Second call must be a no-op (no error, same branch).
	first := s.Branch
	if err := s.EnsureBranch(); err != nil {
		t.Fatalf("EnsureBranch (2nd): %v", err)
	}
	if s.Branch != first {
		t.Errorf("branch changed: %q -> %q", first, s.Branch)
	}
}

func TestIntegration_AddRemote(t *testing.T) {
	s, _ := initTestStore(t)
	// Add a remote and confirm via git.
	if err := s.AddRemote("backup", "git@github.com:TeamMavericKX/.gitissues.git"); err != nil {
		t.Fatalf("AddRemote: %v", err)
	}
	remotes, err := s.ListRemotes()
	if err != nil {
		t.Fatalf("ListRemotes: %v", err)
	}
	found := false
	for _, r := range remotes {
		if r == "backup" {
			found = true
		}
	}
	if !found {
		t.Errorf("remotes = %v, want backup present", remotes)
	}
	// Idempotency: adding the same name should not error.
	if err := s.AddRemote("backup", "git@github.com:TeamMavericKX/.gitissues.git"); err != nil {
		t.Errorf("AddRemote (re-add): %v", err)
	}
}

func TestIntegration_AddRemote_EmptyArgs(t *testing.T) {
	s, _ := initTestStore(t)
	if err := s.AddRemote("", "x"); err == nil {
		t.Error("AddRemote with empty name: want error")
	}
	if err := s.AddRemote("x", ""); err == nil {
		t.Error("AddRemote with empty url: want error")
	}
}

func TestIntegration_ListIssues_Empty(t *testing.T) {
	s, _ := initTestStore(t)
	all, err := s.ListIssues()
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(all) != 0 {
		t.Errorf("len = %d, want 0 on fresh repo", len(all))
	}
}

func TestIntegration_LoadIssue_NotFound(t *testing.T) {
	s, _ := initTestStore(t)
	if _, _, _, err := s.LoadIssue("nope-0001"); err == nil {
		t.Fatal("LoadIssue on missing: want error")
	}
}

func TestIntegration_MultiRepoLayout(t *testing.T) {
	// Two issues in two different repos live side by side; ListIssues
	// returns both, and findIssueDir locates them by ID alone.
	s, _ := initTestStore(t)
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	for _, iss := range []issue.Issue{
		{ID: "job-raft-0001", Repo: "job-raft", Title: "first in A", Author: "gitissues-test", CreatedAt: now},
		{ID: "job-raft-0002", Repo: "job-raft", Title: "second in A", Author: "gitissues-test", CreatedAt: now},
		{ID: "synthvisage-0001", Repo: "synthvisage", Title: "first in B", Author: "gitissues-test", CreatedAt: now},
	} {
		if _, err := s.PutIssue(iss); err != nil {
			t.Fatalf("PutIssue %s: %v", iss.ID, err)
		}
	}
	all, err := s.ListIssues()
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len(all) = %d, want 3 (got %v)", len(all), all)
	}
	if all[0].ID != "job-raft-0001" || all[1].ID != "job-raft-0002" || all[2].ID != "synthvisage-0001" {
		t.Errorf("ordering wrong: %v", all)
	}
}

// Quick sanity: pem imported and used.
var _ = pem.EncodeToMemory
