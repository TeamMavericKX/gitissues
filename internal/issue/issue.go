// Package issue defines the on-disk data model for gitissues.
//
// The model is intentionally small: an issue, a comment, and a state file.
// All three are stored as TOML and are signed by SSH keys at commit time
// (signature verification lives in package crypto, not here).
package issue

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// State is the open/closed status of an issue.
type State string

const (
	StateOpen   State = "open"
	StateClosed State = "closed"
)

// Issue is the root record for a tracked item.
// Once an Issue is written, its fields are immutable. Comments and state
// transitions append new signed files alongside it.
type Issue struct {
	ID         string    `toml:"id"`         // e.g. "job-raft-0042"
	Repo       string    `toml:"repo"`       // e.g. "job-raft"
	Title      string    `toml:"title"`      // one line, <= 120 chars
	Body       string    `toml:"body"`       // free-form markdown
	Author     string    `toml:"author"`     // GH login
	Labels     []string  `toml:"labels"`     // free-form tags
	Assignees  []string  `toml:"assignees"`  // GH logins
	CreatedAt  time.Time `toml:"created_at"` // RFC3339
}

// Comment is an append-only reply on an issue thread.
type Comment struct {
	ID        string    `toml:"id"`         // "<issue-id>-c<seq>", e.g. "job-raft-0042-c0001"
	IssueID   string    `toml:"issue_id"`   // back-reference
	Author    string    `toml:"author"`     // GH login
	Body      string    `toml:"body"`       // free-form markdown
	CreatedAt time.Time `toml:"created_at"` // RFC3339
}

// Validate enforces the rules that catch the most common authoring mistakes.
// We deliberately keep this strict; garbage in the on-disk record breaks verify.
func (i *Issue) Validate() error {
	if strings.TrimSpace(i.ID) == "" {
		return errors.New("issue: id is required")
	}
	if !validID(i.ID) {
		return fmt.Errorf("issue: id %q must match [a-z0-9][a-z0-9-]*", i.ID)
	}
	if strings.TrimSpace(i.Repo) == "" {
		return errors.New("issue: repo is required")
	}
	if strings.TrimSpace(i.Title) == "" {
		return errors.New("issue: title is required")
	}
	if len(i.Title) > 120 {
		return fmt.Errorf("issue: title too long (%d > 120)", len(i.Title))
	}
	if strings.TrimSpace(i.Author) == "" {
		return errors.New("issue: author is required")
	}
	if i.CreatedAt.IsZero() {
		return errors.New("issue: created_at is required")
	}
	return nil
}

// Validate mirrors Issue.Validate for Comment.
func (c *Comment) Validate() error {
	if strings.TrimSpace(c.ID) == "" {
		return errors.New("comment: id is required")
	}
	if !validID(c.ID) {
		return fmt.Errorf("comment: id %q must match [a-z0-9][a-z0-9-]*", c.ID)
	}
	if strings.TrimSpace(c.IssueID) == "" {
		return errors.New("comment: issue_id is required")
	}
	if strings.TrimSpace(c.Author) == "" {
		return errors.New("comment: author is required")
	}
	if strings.TrimSpace(c.Body) == "" {
		return errors.New("comment: body is required")
	}
	if c.CreatedAt.IsZero() {
		return errors.New("comment: created_at is required")
	}
	return nil
}

func validID(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return false
	}
	return true
}

// Slug derives a filesystem-friendly slug from a title.
// We don't try to be clever; lowercase, alnum + dashes, capped at 60 chars.
func Slug(title string) string {
	var b strings.Builder
	b.Grow(len(title))
	prevDash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		case r == ' ' || r == '_' || r == '.' || r == '/' || r == '\\':
			if !prevDash && b.Len() > 0 {
				b.WriteRune('-')
				prevDash = true
			}
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if len(out) > 60 {
		out = out[:60]
		out = strings.TrimRight(out, "-")
	}
	if out == "" {
		out = "untitled"
	}
	return out
}
