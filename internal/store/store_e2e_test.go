// End-to-end integration: drives init → new → list → comment → close
// then verifies the entire commit chain via git verify-commit. This is
// the canonical "the spec actually works" test — every layer of the
// project (store, issue, crypto) gets exercised in a single hermetic
// test repo.
package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TeamMavericKX/gitissues/internal/issue"
	"golang.org/x/crypto/ssh"
)

func TestEndToEnd_LifecycleAndSigningChain(t *testing.T) {
	s, keyDir := initTestStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	// --- 1. new: create the issue and commit ----------------------------
	iss := issue.Issue{
		ID:        "synth-0001",
		Repo:      "synth",
		Title:     "First end-to-end issue",
		Body:      "Body text",
		Author:    "gitissues-test",
		Labels:    []string{"e2e"},
		Assignees: []string{"alice"},
		CreatedAt: now,
	}
	if _, err := s.PutIssue(iss); err != nil {
		t.Fatalf("PutIssue: %v", err)
	}
	if _, err := s.Commit("new: synth-0001 first end to end issue"); err != nil {
		t.Fatalf("Commit (new): %v", err)
	}

	// --- 2. list: ListIssues finds the one we made ----------------------
	all, err := s.ListIssues()
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(all) != 1 || all[0].ID != "synth-0001" {
		t.Fatalf("ListIssues after new: %+v", all)
	}

	// --- 3. comment: append two comments --------------------------------
	for i, body := range []string{"first reply", "second reply"} {
		c := issue.Comment{
			IssueID:   "synth-0001",
			Author:    "gitissues-test",
			Body:      body,
			CreatedAt: now.Add(time.Duration(i+1) * time.Minute),
		}
		if _, err := s.PutComment(c); err != nil {
			t.Fatalf("PutComment %d: %v", i, err)
		}
		if _, err := s.Commit("comment: synth-0001 reply"); err != nil {
			t.Fatalf("Commit (comment %d): %v", i, err)
		}
	}

	// --- 4. close: SetState to closed, commit ---------------------------
	if err := s.SetState("synth-0001", issue.StateClosed); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if _, err := s.Commit("close: synth-0001 done"); err != nil {
		t.Fatalf("Commit (close): %v", err)
	}

	// --- 5. verify: LoadIssue round-trips, ListIssues still works ------
	got, comments, state, err := s.LoadIssue("synth-0001")
	if err != nil {
		t.Fatalf("LoadIssue: %v", err)
	}
	if got.Title != "First end-to-end issue" {
		t.Errorf("Title = %q", got.Title)
	}
	if state != issue.StateClosed {
		t.Errorf("state = %q, want closed", state)
	}
	if len(comments) != 2 {
		t.Errorf("len(comments) = %d, want 2", len(comments))
	}

	// --- 6. verify the signing chain end-to-end -------------------------
	// Walk every commit on the org branch; for each one, ask git
	// verify-commit what it thinks, and confirm "Good signature" appears.
	//
	// EnsureBranch leaves the org branch checked out but commits empty;
	// our 4 writes produce 4 signed commits on top, so we expect exactly 4.
	out, err := s.run("log", "--pretty=%H")
	if err != nil {
		t.Fatalf("git log: %v", err)
	}
	hashes := splitNonEmpty(out)
	if len(hashes) != 4 {
		t.Fatalf("expected 4 commits (new + 2 comments + close), got %d", len(hashes))
	}
	for _, h := range hashes {
		vOut, err := s.run("verify-commit", h)
		if err != nil {
			t.Fatalf("verify-commit %s: %v\n%s", h, err, vOut)
		}
		// git verify-commit output includes a line like
		// `Good "git" signature for <principal> with <key>...` or
		// `gpg: Good signature from ...`. Match "Good" + "signature".
		lc := strings.ToLower(vOut)
		if !strings.Contains(lc, "good") || !strings.Contains(lc, "signature") {
			t.Errorf("commit %s: verify-commit did not report a good signature\n%s", h, vOut)
		}
	}

	// --- 7. verify the signing key file we used is well-formed ---------
	// Sanity check: the test signing key path we passed to git config
	// exists and is a real file. This catches the case where the test
	// environment somehow set the path to a missing file.
	privPath := filepath.Join(keyDir, "id_ed25519")
	if _, err := os.Stat(privPath); err != nil {
		t.Errorf("test signing key %s missing: %v", privPath, err)
	}
	privBytes, err := os.ReadFile(privPath)
	if err != nil {
		t.Fatalf("read priv key: %v", err)
	}
	if _, err := ssh.ParsePrivateKey(privBytes); err != nil {
		t.Errorf("test priv key %s unparseable: %v", privPath, err)
	}
}

// TestEndToEnd_TwoRepos verifies that the store can host issues from
// more than one repo in the same org branch and they don't collide in
// the file system layout.
func TestEndToEnd_TwoRepos(t *testing.T) {
	s, _ := initTestStore(t)
	now := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)

	for _, iss := range []issue.Issue{
		{ID: "alpha-0001", Repo: "alpha", Title: "alpha issue", Author: "x", CreatedAt: now},
		{ID: "beta-0001", Repo: "beta", Title: "beta issue", Author: "y", CreatedAt: now},
		{ID: "alpha-0002", Repo: "alpha", Title: "second alpha", Author: "x", CreatedAt: now},
	} {
		if _, err := s.PutIssue(iss); err != nil {
			t.Fatalf("PutIssue %s: %v", iss.ID, err)
		}
		if _, err := s.Commit("new: " + iss.ID); err != nil {
			t.Fatalf("Commit %s: %v", iss.ID, err)
		}
	}

	all, err := s.ListIssues()
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len = %d, want 3", len(all))
	}
	// ListIssues returns them in the order we created them, but be
	// defensive: count per repo.
	byRepo := map[string]int{}
	for _, i := range all {
		byRepo[i.Repo]++
	}
	if byRepo["alpha"] != 2 {
		t.Errorf("alpha count = %d, want 2", byRepo["alpha"])
	}
	if byRepo["beta"] != 1 {
		t.Errorf("beta count = %d, want 1", byRepo["beta"])
	}
}
