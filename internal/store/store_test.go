package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TeamMavericKX/gitissues/internal/issue"
)

func TestSlugOf(t *testing.T) {
	// SlugOf is a thin wrapper around issue.Slug — sanity check it
	// produces the same output and is exported.
	if got := SlugOf("Hello World"); got != "hello-world" {
		t.Errorf("SlugOf(\"Hello World\") = %q, want hello-world", got)
	}
	if got := SlugOf(""); got != "untitled" {
		t.Errorf("SlugOf(\"\") = %q, want untitled", got)
	}
}

func TestLooksLikeSingleLine(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"hello", true},
		{"new: job-raft-0042 add verify chain", true},
		{"line1\nline2", false},
		{"with\rcarriage", false},
		{"with\r\ncrlf", false},
		{"", true},
	}
	for _, c := range cases {
		if got := looksLikeSingleLine(c.in); got != c.want {
			t.Errorf("looksLikeSingleLine(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestSplitNonEmpty(t *testing.T) {
	in := "  alpha  \nbeta\n   \n\ngamma  \n"
	want := []string{"alpha", "beta", "gamma"}
	got := splitNonEmpty(in)
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d (got %v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSplitNonEmpty_Empty(t *testing.T) {
	got := splitNonEmpty("")
	if len(got) != 0 {
		t.Errorf("len = %d, want 0", len(got))
	}
}

func TestLocalBranchName_StripsRefsHeads(t *testing.T) {
	s := &Store{Branch: "refs/heads/issues-org"}
	if got := s.LocalBranchName(); got != "issues-org" {
		t.Errorf("LocalBranchName() = %q, want issues-org", got)
	}
}

func TestLocalBranchName_StripsRefs(t *testing.T) {
	s := &Store{Branch: "refs/issues-org"}
	if got := s.LocalBranchName(); got != "issues-org" {
		t.Errorf("LocalBranchName() = %q, want issues-org", got)
	}
}

func TestLocalBranchName_Short(t *testing.T) {
	s := &Store{Branch: "issues-org"}
	if got := s.LocalBranchName(); got != "issues-org" {
		t.Errorf("LocalBranchName() = %q, want issues-org", got)
	}
}

func TestBranchOrigin(t *testing.T) {
	s := &Store{Branch: "refs/heads/issues-org"}
	if got := s.BranchOrigin(); got != "refs/remotes/origin/issues-org" {
		t.Errorf("BranchOrigin() = %q, want refs/remotes/origin/issues-org", got)
	}
}

func TestOpen_EmptyDir(t *testing.T) {
	if _, err := Open("", "issues-org"); err == nil || !strings.Contains(err.Error(), "dir is required") {
		t.Errorf("err = %v, want dir is required", err)
	}
}

func TestOpen_DefaultBranch(t *testing.T) {
	// Make a dir that LOOKS like a git repo (has .git/) and assert
	// Open leaves Branch on the canonical default when none is given.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.Branch != "refs/heads/issues-org" {
		t.Errorf("Branch = %q, want refs/heads/issues-org", s.Branch)
	}
}

func TestOpen_NotARepo(t *testing.T) {
	dir := t.TempDir() // no .git/
	if _, err := Open(dir, "issues-org"); err == nil || !strings.Contains(err.Error(), "not a git repo") {
		t.Errorf("err = %v, want not a git repo", err)
	}
}

func TestSetIdentity(t *testing.T) {
	s := &Store{}
	s.SetIdentity("10xdev4u-alt", "10xdev4u@gmail.com", "/tmp/key")
	if s.GitUserName != "10xdev4u-alt" {
		t.Errorf("GitUserName = %q", s.GitUserName)
	}
	if s.GitUserEmail != "10xdev4u@gmail.com" {
		t.Errorf("GitUserEmail = %q", s.GitUserEmail)
	}
	if s.SigningKey != "/tmp/key" {
		t.Errorf("SigningKey = %q", s.SigningKey)
	}
}

func TestSetState_Invalid(t *testing.T) {
	// SetState validates the value FIRST, before touching the disk, so
	// an invalid state should error even when the issue dir doesn't
	// exist.
	dir := t.TempDir()
	s := &Store{Dir: dir}
	err := s.SetState("nope", issue.State("bogus"))
	if err == nil {
		t.Fatal("want error for unknown state, got nil")
	}
	if !strings.Contains(err.Error(), "invalid state") {
		t.Errorf("err = %v, want contains 'invalid state'", err)
	}
}
