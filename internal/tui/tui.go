// Package tui implements a small Bubble Tea interface for browsing
// issues: a list view (j/k nav, enter to open) and a detail view
// (q/esc to go back). The package is intentionally thin — it owns
// presentation, not data. Callers pass a []Row (a projection of
// issue.Issue + state) and the detail view pulls a fresh LoadIssue
// via the supplied LoadFunc, so the model stays in sync with the
// meta-repo even across commits pulled in by sync.
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Row is the flat shape rendered in the list view. It must be
// derivable from issue.Issue + state without re-reading the disk
// for every line.
type Row struct {
	ID     string
	Repo   string
	Title  string
	State  string
	Author string
}

// LoadFunc resolves an issue ID to a body + comments for the detail view.
// Returning an error is rendered as a one-line message; the TUI does not
// exit on a single load failure.
type LoadFunc func(id string) (body string, comments []string, err error)

// Styles groups every visual token used by the TUI. Defaults give a
// readable but unflashy look that survives basic terminals.
type Styles struct {
	Header   lipgloss.Style
	Selected lipgloss.Style
	State    lipgloss.Style // open/closed badge
	Cursor   string         // e.g. "▶ " or ">"
	Help     lipgloss.Style
	Border   lipgloss.Style
}

// DefaultStyles returns the bundled color choices. Callers can mutate
// fields before constructing the model.
func DefaultStyles() Styles {
	return Styles{
		Header: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#7F9CF5")).
			Padding(0, 1).
			MarginBottom(1),
		Selected: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FAFAFA")).
			Background(lipgloss.Color("#3C3836")),
		State: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FABD2F")).
			Bold(true),
		Cursor: "▶ ",
		Help: lipgloss.NewStyle().
			Foreground(lipgloss.Color("#7C6F64")).
			MarginTop(1),
		Border: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#504945")).
			Padding(0, 1),
	}
}

// ----- list model -----

// listModel is the Bubble Tea model for the list view.
type listModel struct {
	rows   []Row
	cursor int
	styles Styles
	width  int
	height int
	onOpen func(id string) tea.Cmd
	quitting bool
}

// NewList returns a list model with sensible defaults. The caller
// supplies the rows and an onOpen callback that is invoked when the
// user hits Enter — typically this returns a tea.Quit + an externally
// consumed message that switches to the detail view.
func NewList(rows []Row, styles Styles, onOpen func(id string) tea.Cmd) listModel {
	if styles.Cursor == "" {
		styles = DefaultStyles()
	}
	return listModel{
		rows:   rows,
		styles: styles,
		onOpen: onOpen,
	}
}

func (m listModel) Init() tea.Cmd { return nil }

func (m listModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c", "esc":
			m.quitting = true
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.rows)-1 {
				m.cursor++
			}
		case "home", "g":
			m.cursor = 0
		case "end", "G":
			if len(m.rows) > 0 {
				m.cursor = len(m.rows) - 1
			}
		case "enter":
			if m.cursor < len(m.rows) && m.onOpen != nil {
				return m, m.onOpen(m.rows[m.cursor].ID)
			}
		}
	}
	return m, nil
}

func (m listModel) View() string {
	if m.quitting {
		return ""
	}
	var b strings.Builder
	b.WriteString(m.styles.Header.Render("gitissues — pick an issue"))
	b.WriteString("\n")
	if len(m.rows) == 0 {
		b.WriteString("\nno issues yet — try `gitissues new`\n")
		return b.String()
	}
	for i, r := range m.rows {
		cursor := "  "
		row := fmt.Sprintf("%-22s %-16s %-9s %s", r.ID, r.Repo, r.State, r.Title)
		if i == m.cursor {
			cursor = m.styles.Cursor
			row = m.styles.Selected.Render(row)
		}
		b.WriteString(cursor)
		b.WriteString(row)
		b.WriteString("\n")
	}
	b.WriteString(m.styles.Help.Render("↑/↓ or j/k to move • enter to open • q to quit"))
	return b.String()
}

// ----- detail model -----

// DetailModel is the Bubble Tea model for the detail view.
type DetailModel struct {
	id       string
	title    string
	state    string
	author   string
	created  string
	body     string
	comments []string
	offset   int
	loading  bool
	err      string
	styles   Styles
	load     LoadFunc
	quitting bool
	back     bool // true when user hit back, not quit
}

// NewDetail returns a detail model that lazy-loads via load. The
// model is in "loading" state until Update receives a loadedMsg.
func NewDetail(id, title, state, author, created string, load LoadFunc, styles Styles) DetailModel {
	return DetailModel{
		id:      id,
		title:   title,
		state:   state,
		author:  author,
		created: created,
		loading: true,
		load:    load,
		styles:  styles,
	}
}

type loadedMsg struct {
	body     string
	comments []string
	err      error
}

func (m DetailModel) Init() tea.Cmd {
	if m.load == nil {
		return nil
	}
	id := m.id
	return func() tea.Msg {
		body, comments, err := m.load(id)
		return loadedMsg{body: body, comments: comments, err: err}
	}
}

func (m DetailModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case loadedMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err.Error()
		} else {
			m.body = msg.body
			m.comments = msg.comments
		}
	case tea.WindowSizeMsg:
		// detail view is short; size is informational only for now
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "esc", "b", "left", "h":
			m.back = true
			return m, tea.Quit
		case "up", "k":
			if m.offset > 0 {
				m.offset--
			}
		case "down", "j", " ":
			m.offset++
		}
	}
	return m, nil
}

func (m DetailModel) View() string {
	if m.quitting {
		return ""
	}
	var b strings.Builder
	b.WriteString(m.styles.Header.Render(fmt.Sprintf("# %s — %s", m.id, m.title)))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("state:   %s\n", m.styles.State.Render(m.state)))
	b.WriteString(fmt.Sprintf("author:  %s\n", m.author))
	b.WriteString(fmt.Sprintf("created: %s\n", m.created))
	b.WriteString("\n")
	if m.loading {
		b.WriteString("loading…\n")
	} else if m.err != "" {
		b.WriteString(fmt.Sprintf("error: %s\n", m.err))
	} else {
		if m.body != "" {
			b.WriteString(m.body)
			b.WriteString("\n\n")
		}
		for i, c := range m.comments {
			fmt.Fprintf(&b, "[comment %d]\n%s\n\n", i+1, c)
		}
	}
	b.WriteString(m.styles.Help.Render("↑/↓ to scroll • esc/b to back • q to quit"))
	return b.String()
}

// Back reports whether the user pressed back (vs. quit) on the last
// Update. Useful for the caller to decide whether to re-show the list
// or exit the program.
func (m DetailModel) Back() bool { return m.back }

// ----- entry points -----

// RunList is a one-shot helper that runs the list view to completion.
// It returns the ID the user selected (empty on quit). The detail
// view is the caller's responsibility — typically called from inside
// the onOpen callback.
func RunList(rows []Row, onOpen func(id string) tea.Cmd) (string, error) {
	if len(rows) == 0 {
		// Avoid starting a tea program on a terminal-less CI box.
		return "", nil
	}
	model := NewList(rows, DefaultStyles(), onOpen)
	p := tea.NewProgram(model)
	final, err := p.Run()
	if err != nil {
		return "", err
	}
	if m, ok := final.(listModel); ok {
		if m.quitting {
			return "", nil
		}
	}
	return "", nil
}
