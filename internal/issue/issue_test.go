package issue

import (
	"strings"
	"testing"
	"time"
)

func TestSlug_Basic(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"Hello World", "hello-world"},
		{"  Trim me  ", "trim-me"},
		{"snake_case", "snake-case"},
		{"dotted.title", "dotted-title"},
		{"a/b\\c", "a-b-c"},
		{"emoji \xf0\x9f\x92\xa9 is dropped", "emoji-is-dropped"},
		{"", "untitled"},
		{"---", "untitled"},
		{"x", "x"},
		{strings.Repeat("a", 200), strings.Repeat("a", 60)},
	}
	for _, c := range cases {
		got := Slug(c.in)
		if got != c.want {
			t.Errorf("Slug(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestIssueValidate(t *testing.T) {
	good := Issue{
		ID:        "job-raft-0042",
		Repo:      "job-raft",
		Title:     "Wire the verification chain",
		Author:    "10xdev4u-alt",
		CreatedAt: time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC),
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("good Issue.Validate() = %v, want nil", err)
	}

	bad := []struct {
		name string
		mut  func(*Issue)
		want string
	}{
		{"empty id", func(i *Issue) { i.ID = "" }, "id is required"},
		{"whitespace id", func(i *Issue) { i.ID = "   " }, "id is required"},
		{"id with uppercase", func(i *Issue) { i.ID = "Job-Raft" }, "must match"},
		{"id with space", func(i *Issue) { i.ID = "job raft" }, "must match"},
		{"id with slash", func(i *Issue) { i.ID = "job/raft" }, "must match"},
		{"empty repo", func(i *Issue) { i.Repo = "" }, "repo is required"},
		{"empty title", func(i *Issue) { i.Title = "" }, "title is required"},
		{"long title", func(i *Issue) { i.Title = strings.Repeat("x", 121) }, "title too long"},
		{"empty author", func(i *Issue) { i.Author = "" }, "author is required"},
		{"zero created", func(i *Issue) { i.CreatedAt = time.Time{} }, "created_at is required"},
	}
	for _, c := range bad {
		t.Run(c.name, func(t *testing.T) {
			iss := good
			c.mut(&iss)
			err := iss.Validate()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not contain %q", err, c.want)
			}
		})
	}
}

func TestCommentValidate(t *testing.T) {
	good := Comment{
		ID:        "job-raft-0042-c0001",
		IssueID:   "job-raft-0042",
		Author:    "10xdev4u-alt",
		Body:      "I think this needs a genesis exemption.",
		CreatedAt: time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC),
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("good Comment.Validate() = %v, want nil", err)
	}

	bad := []struct {
		name string
		mut  func(*Comment)
		want string
	}{
		{"empty id", func(c *Comment) { c.ID = "" }, "id is required"},
		{"bad id chars", func(c *Comment) { c.ID = "c_0001" }, "must match"},
		{"empty issue id", func(c *Comment) { c.IssueID = "" }, "issue_id is required"},
		{"empty author", func(c *Comment) { c.Author = "" }, "author is required"},
		{"empty body", func(c *Comment) { c.Body = "" }, "body is required"},
		{"whitespace body", func(c *Comment) { c.Body = "   \n  " }, "body is required"},
		{"zero created", func(c *Comment) { c.CreatedAt = time.Time{} }, "created_at is required"},
	}
	for _, c := range bad {
		t.Run(c.name, func(t *testing.T) {
			cm := good
			c.mut(&cm)
			err := cm.Validate()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not contain %q", err, c.want)
			}
		})
	}
}

func TestValidID(t *testing.T) {
	// validID only restricts the character set; it does NOT enforce
	// shape (e.g. "no leading dash") — that comes from Validate via the
	// surrounding test. Keep the cases aligned with the loop in issue.go.
	good := []string{"a", "1", "a-1", "abc-def-ghi", strings.Repeat("a", 64), "-abc", "abc-", "---"}
	bad := []string{"", "A", "_", "abc def", "/abc", "abc.def"}
	for _, s := range good {
		if !validID(s) {
			t.Errorf("validID(%q) = false, want true", s)
		}
	}
	for _, s := range bad {
		if validID(s) {
			t.Errorf("validID(%q) = true, want false", s)
		}
	}
}
