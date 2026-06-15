package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDefaultStyles_NonEmpty(t *testing.T) {
	s := DefaultStyles()
	if s.Cursor == "" {
		t.Error("Cursor should be non-empty by default")
	}
	if s.Header.Render("x") == "" {
		t.Error("Header.Render should produce output")
	}
}

func TestListModel_View_Empty(t *testing.T) {
	m := NewList(nil, DefaultStyles(), nil)
	v := m.View()
	if !strings.Contains(v, "no issues yet") {
		t.Errorf("empty list view should show placeholder, got %q", v)
	}
}

func TestListModel_View_Rows(t *testing.T) {
	rows := []Row{
		{ID: "job-raft-0001", Repo: "job-raft", Title: "first", State: "open", Author: "alice"},
		{ID: "synthvisage-0007", Repo: "synthvisage", Title: "second", State: "closed", Author: "bob"},
	}
	m := NewList(rows, DefaultStyles(), nil)
	v := m.View()
	for _, want := range []string{"job-raft-0001", "synthvisage-0007", "first", "second", "open", "closed"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q\n---\n%s", want, v)
		}
	}
}

func TestListModel_Navigation(t *testing.T) {
	rows := []Row{
		{ID: "a", Repo: "x", Title: "tA", State: "open"},
		{ID: "b", Repo: "x", Title: "tB", State: "open"},
		{ID: "c", Repo: "x", Title: "tC", State: "open"},
	}
	m := NewList(rows, DefaultStyles(), nil)
	// Initial cursor: 0.
	if m.cursor != 0 {
		t.Errorf("initial cursor = %d, want 0", m.cursor)
	}
	// Down.
	m2, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = m2.(listModel)
	if m.cursor != 1 {
		t.Errorf("after down: cursor = %d, want 1", m.cursor)
	}
	// Down again.
	m2, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = m2.(listModel)
	if m.cursor != 2 {
		t.Errorf("after 2x down: cursor = %d, want 2", m.cursor)
	}
	// Down past the end is a no-op.
	m2, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = m2.(listModel)
	if m.cursor != 2 {
		t.Errorf("clamp: cursor = %d, want 2", m.cursor)
	}
	// Up.
	m2, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = m2.(listModel)
	if m.cursor != 1 {
		t.Errorf("after up: cursor = %d, want 1", m.cursor)
	}
	// j / k.
	m2, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m = m2.(listModel)
	if m.cursor != 2 {
		t.Errorf("after j: cursor = %d, want 2", m.cursor)
	}
	m2, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	m = m2.(listModel)
	if m.cursor != 1 {
		t.Errorf("after k: cursor = %d, want 1", m.cursor)
	}
	// Home / End.
	m2, _ = m.Update(tea.KeyMsg{Type: tea.KeyHome})
	m = m2.(listModel)
	if m.cursor != 0 {
		t.Errorf("after home: cursor = %d, want 0", m.cursor)
	}
	m2, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	m = m2.(listModel)
	if m.cursor != 2 {
		t.Errorf("after end: cursor = %d, want 2", m.cursor)
	}
}

func TestListModel_QuitKeys(t *testing.T) {
	rows := []Row{{ID: "a", Repo: "x", Title: "t", State: "open"}}
	m := NewList(rows, DefaultStyles(), nil)
	for _, k := range []string{"q", "ctrl+c", "esc"} {
		m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		if cmd == nil {
			t.Errorf("key %q: expected tea.Quit, got nil cmd", k)
		}
		m = m2.(listModel)
	}
}

func TestListModel_EnterTriggersOnOpen(t *testing.T) {
	rows := []Row{
		{ID: "id1", Repo: "x", Title: "t", State: "open"},
	}
	called := make(chan string, 1)
	cb := func(id string) tea.Cmd {
		called <- id
		return tea.Quit
	}
	m := NewList(rows, DefaultStyles(), cb)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter should produce a command")
	}
	if got := <-called; got != "id1" {
		t.Errorf("onOpen called with %q, want id1", got)
	}
}

func TestDetailModel_View_LoadingThenLoaded(t *testing.T) {
	load := func(id string) (string, []string, error) {
		return "body text", []string{"first comment", "second comment"}, nil
	}
	m := NewDetail("a-1", "title here", "open", "alice", "2026-06-15", load, DefaultStyles())
	v := m.View()
	if !strings.Contains(v, "loading") {
		t.Errorf("fresh detail view should show loading, got %q", v)
	}
	// Drive the load: call Init to get the cmd, run it, feed the msg back.
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init should return a load command")
	}
	msg := cmd()
	m2, _ := m.Update(msg)
	m = m2.(DetailModel)
	v = m.View()
	for _, want := range []string{"body text", "first comment", "second comment", "a-1", "title here", "alice"} {
		if !strings.Contains(v, want) {
			t.Errorf("loaded detail missing %q", want)
		}
	}
}

func TestDetailModel_LoadError(t *testing.T) {
	load := func(id string) (string, []string, error) {
		return "", nil, errSentinel{"boom"}
	}
	m := NewDetail("a-1", "title", "open", "x", "2026-06-15", load, DefaultStyles())
	msg := m.Init()()
	m2, _ := m.Update(msg)
	v := m2.(DetailModel).View()
	if !strings.Contains(v, "boom") {
		t.Errorf("error message should appear, got %q", v)
	}
}

func TestDetailModel_BackVsQuit(t *testing.T) {
	t.Run("esc", func(t *testing.T) {
		m := NewDetail("a-1", "t", "open", "x", "ts", nil, DefaultStyles())
		m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		m = m2.(DetailModel)
		if !m.Back() {
			t.Error("esc should set Back()")
		}
		if cmd == nil {
			t.Error("esc should produce tea.Quit")
		}
	})
	t.Run("q", func(t *testing.T) {
		m := NewDetail("a-1", "t", "open", "x", "ts", nil, DefaultStyles())
		m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
		m = m2.(DetailModel)
		if m.Back() {
			t.Error("q should not set Back()")
		}
		if cmd == nil {
			t.Error("q should produce tea.Quit")
		}
	})
}

func TestRunList_EmptyShortCircuits(t *testing.T) {
	// Empty rows should not start a tea program (which would fail in a
	// non-TTY test env). Just confirm RunList returns immediately.
	id, err := RunList(nil, nil)
	if err != nil {
		t.Errorf("err = %v", err)
	}
	if id != "" {
		t.Errorf("id = %q, want empty", id)
	}
}

// errSentinel is a tiny error type so we can test error rendering
// without dragging in fmt.
type errSentinel struct{ s string }

func (e errSentinel) Error() string { return e.s }
