package main

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var (
	bold     = lipgloss.NewStyle().Bold(true)
	dim      = lipgloss.NewStyle().Faint(true)
	red      = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	green    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	selected = lipgloss.NewStyle().Reverse(true).Bold(true)
)

type operation struct {
	account, key, date, label, status, currency string
	amount                                      float64
}

type balance struct {
	account, currency, fetched string
	amount                     float64
}

type model struct {
	balances          []balance
	operations        []operation
	account           int // 0 = all, otherwise index+1 in balances
	offset            int
	width, height     int
	search            string
	searching, months bool
}

// clean strips control characters from the labels sent by banks.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, s)
}

func loadModel(db *sql.DB) (model, error) {
	var m model
	// Latest snapshot of each account; the first balance type returned.
	rows, err := db.Query(`SELECT account, currency, fetched, amount FROM balances
		WHERE rowid IN (SELECT MIN(rowid) FROM balances b WHERE fetched =
			(SELECT MAX(fetched) FROM balances WHERE account = b.account) GROUP BY account)
		ORDER BY account`)
	if err != nil {
		return m, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b balance
		if err := rows.Scan(&b.account, &b.currency, &b.fetched, &b.amount); err != nil {
			return m, err
		}
		m.balances = append(m.balances, b)
	}
	if err := rows.Err(); err != nil {
		return m, err
	}
	ops, err := db.Query(`SELECT account, key, date, label, status, currency, amount
		FROM operations ORDER BY date DESC, key`)
	if err != nil {
		return m, err
	}
	defer func() { _ = ops.Close() }()
	for ops.Next() {
		var o operation
		if err := ops.Scan(&o.account, &o.key, &o.date, &o.label, &o.status, &o.currency, &o.amount); err != nil {
			return m, err
		}
		o.label = clean(o.label)
		m.operations = append(m.operations, o)
	}
	return m, ops.Err()
}

func (m model) filtered() []operation {
	needle := strings.ToLower(m.search)
	return slices.DeleteFunc(slices.Clone(m.operations), func(o operation) bool {
		if m.account > 0 && o.account != m.balances[m.account-1].account {
			return true
		}
		return !strings.Contains(strings.ToLower(o.date+" "+o.label), needle)
	})
}

func money2(v float64, currency string) string {
	s := fmt.Sprintf("%+10.2f %s", v, currency)
	if v < 0 {
		return red.Render(s)
	}
	return green.Render(s)
}

// lines returns the rows of the displayed list (transactions or months).
func (m model) lines() []string {
	var out []string
	if m.months {
		for _, t := range monthlyTotals(m.filtered()) {
			out = append(out, fmt.Sprintf("%-8s  in %s   out %s   net %s", t.Month,
				money2(t.In, t.Currency), money2(t.Out, t.Currency), money2(t.In+t.Out, t.Currency)))
		}
		return out
	}
	for _, o := range m.filtered() {
		mark := " "
		if o.status != "BOOK" {
			mark = "…"
		}
		bank, _, _ := strings.Cut(o.account, " ")
		out = append(out, fmt.Sprintf("%-10s %s %s  %s  %s", o.date, mark,
			money2(o.amount, o.currency), dim.Render(fmt.Sprintf("%-7.7s", bank)), o.label))
	}
	return out
}

func (m model) Init() tea.Cmd { return nil }

func (m model) pageSize() int { return max(1, m.height-len(m.balances)-7) }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyMsg:
		key := msg.String()
		if key == "ctrl+c" {
			return m, tea.Quit
		}
		if m.searching {
			switch msg.Type {
			case tea.KeyEnter:
				m.searching = false
			case tea.KeyEsc:
				m.searching, m.search = false, ""
			case tea.KeyBackspace:
				if r := []rune(m.search); len(r) > 0 {
					m.search = string(r[:len(r)-1])
				}
			case tea.KeyRunes, tea.KeySpace:
				m.search += string(msg.Runes)
			}
			m.offset = 0
			return m, nil
		}
		switch key {
		case "q":
			return m, tea.Quit
		case "esc":
			m.search, m.offset = "", 0
		case "/":
			m.searching = true
		case "tab", "right", "l":
			m.account, m.offset = (m.account+1)%(len(m.balances)+1), 0
		case "shift+tab", "left", "h":
			m.account, m.offset = (m.account+len(m.balances))%(len(m.balances)+1), 0
		case "m":
			m.months, m.offset = !m.months, 0
		case "up", "k":
			m.offset--
		case "down", "j":
			m.offset++
		case "pgup":
			m.offset -= m.pageSize()
		case "pgdown", " ":
			m.offset += m.pageSize()
		case "home", "g":
			m.offset = 0
		case "end", "G":
			m.offset = len(m.lines())
		}
	}
	m.offset = max(0, min(m.offset, len(m.lines())-m.pageSize()))
	return m, nil
}

func (m model) View() string {
	out := []string{bold.Render("Accounts")}
	entry := func(i int, text string) {
		if i == m.account {
			text = selected.Render(text)
		}
		out = append(out, " "+text)
	}
	entry(0, "All accounts")
	for i, b := range m.balances {
		entry(i+1, fmt.Sprintf("%-28s %10.2f %s   as of %.10s", b.account, b.amount, b.currency, b.fetched))
	}
	title := "Transactions"
	if m.months {
		title = "Monthly totals"
	}
	if m.searching {
		title += "   search: " + m.search + "█"
	} else if m.search != "" {
		title += "   filter: " + m.search
	}
	lines := m.lines()
	out = append(out, "", bold.Render(title))
	end := min(len(lines), m.offset+m.pageSize())
	out = append(out, lines[min(m.offset, end):end]...)
	if len(lines) == 0 {
		out = append(out, dim.Render("no transactions"))
	}
	out = append(out, "", dim.Render(fmt.Sprintf(
		"%d-%d/%d  ↑↓ scroll  ←→ account  / search  m months  esc clear  q quit",
		min(m.offset+1, end), end, len(lines))))
	if m.width > 0 {
		cut := lipgloss.NewStyle().MaxWidth(m.width)
		for i := range out {
			out[i] = cut.Render(out[i])
		}
	}
	return strings.Join(out, "\n")
}

func cmdTUI() error {
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	m, err := loadModel(db)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}
