// Sync-with-mirrors integration test. Spec acceptance §8.4:
// "`gitissues sync` pulls from 2+ mirrors without conflict".
//
// We set up:
//   - repo A = the local store, with the org branch empty
//   - repo B = a bare mirror containing one signed commit on the
//     org branch
//   - repo C = a bare mirror containing the same commit (and only the
//     same commit) on the org branch
//
// Then we add B and C as remotes on A, call Store.Sync, and assert:
//   - the function returns no error
//   - both remotes are reported as fetched
//   - A's local org branch now has the commit from the mirrors
//
// This is hermetic: no network, no github, no ssh-agent — both
// mirrors are local bare repos on disk.
package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// makeBareMirror creates a bare git repo at <root>/mirror.git and
// writes one signed commit on the org branch by shelling out to git
// with the in-test signing key. The mirror is bare so the test can
// use it as a fetch source. <root> is created if it doesn't exist.
func makeBareMirror(t *testing.T, root, privPath, allowedSigners, branch string) string {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(root, "mirror.git")
	mustRun(t, root, "", "git", "init", "--bare", "-b", branch, mirror)
	// Configure the bare repo to sign commits with our test key, so
	// the one commit we push is a properly-signed one. (Bare repos
	// don't have a working tree, but `git --git-dir=<bare>` and
	// explicit `git -c` flags work for `git commit` against a
	// separate worktree we set up temporarily.)
	work := filepath.Join(root, "mirror-work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	mustRun(t, work, "", "git", "init", "-q", "-b", branch, work)
	mustRun(t, work, "", "git", "remote", "add", "origin", mirror)
	mustRun(t, work, "", "git", "config", "user.name", "gitissues-test")
	mustRun(t, work, "", "git", "config", "user.email", "test@gitissues")
	mustRun(t, work, "", "git", "config", "commit.gpgsign", "true")
	mustRun(t, work, "", "git", "config", "gpg.format", "ssh")
	mustRun(t, work, "", "git", "config", "user.signingkey", privPath)
	mustRun(t, work, "", "git", "config", "gpg.ssh.allowedSignersFile", allowedSigners)
	// Create the initial commit on a regular branch then push it to
	// the bare remote as the org branch.
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("mirror seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, work, "", "git", "add", "README.md")
	mustRun(t, work, "", "git", "commit", "-q", "-m", "mirror: seed")
	mustRun(t, work, "", "git", "push", "-q", "origin", branch)
	return mirror
}

func TestSync_WithTwoMirrors(t *testing.T) {
	// Step 1: build a store A that has the org branch checked out
	// (empty). Use initTestStore so the signing chain is wired up.
	s, keyDir := initTestStore(t)

	// The priv key is in keyDir/id_ed25519; locate the test repo's
	// allowedSigners file by reading git config.
	privPath := filepath.Join(keyDir, "id_ed25519")
	allowedSigners := readGitConfig(t, s.Dir, "gpg.ssh.allowedsignersfile")
	if allowedSigners == "" {
		t.Fatal("could not read gpg.ssh.allowedSignersFile from test repo")
	}

	// Step 2: build two bare mirrors, each with one signed commit on
	// the org branch. Each mirror gets its own dedicated worktree
	// subdir so their git config doesn't bleed into one another.
	root := t.TempDir()
	mirrorA := makeBareMirror(t, filepath.Join(root, "a"), privPath, allowedSigners, "issues-org")
	mirrorB := makeBareMirror(t, filepath.Join(root, "b"), privPath, allowedSigners, "issues-org")

	// Step 3: add both as remotes. Sync fast-forwards the local
	// branch off the remote named "origin" (BranchOrigin returns
	// refs/remotes/origin/<short>), so we add the first mirror as
	// "origin" so the fast-forward can find it. The second mirror
	// exercises the multi-remote fetch loop.
	if err := s.AddRemote("origin", mirrorA); err != nil {
		t.Fatalf("AddRemote origin: %v", err)
	}
	if err := s.AddRemote("mirrorB", mirrorB); err != nil {
		t.Fatalf("AddRemote mirrorB: %v", err)
	}

	// Step 4: run Sync against both remotes.
	ok, err := s.Sync([]string{"origin", "mirrorB"})
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(ok) != 2 {
		t.Errorf("len(ok) = %d, want 2 (got %v)", len(ok), ok)
	}
	for _, name := range []string{"origin", "mirrorB"} {
		found := false
		for _, r := range ok {
			if r == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Sync did not report %s as fetched (got %v)", name, ok)
		}
	}

	// Step 5: confirm the org branch now has a commit (the one the
	// mirrors pushed). The branch is "issues-org" locally.
	localBranch := s.LocalBranchName()
	tip, err := s.run("rev-parse", "--verify", "refs/heads/"+localBranch)
	if err != nil {
		t.Fatalf("rev-parse local org branch: %v", err)
	}
	tip = strings.TrimSpace(tip)
	if len(tip) != 40 {
		t.Errorf("tip = %q, want 40 hex chars", tip)
	}

	// Sanity: a known file from the mirror should now be in the
	// store's working tree.
	if _, err := os.Stat(filepath.Join(s.Dir, "README.md")); err != nil {
		t.Errorf("README.md from mirror not present in store: %v", err)
	}
}

func readGitConfig(t *testing.T, dir, key string) string {
	t.Helper()
	cmd := exec.Command("git", "config", "--get", key)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
