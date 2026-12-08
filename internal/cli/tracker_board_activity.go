package cli

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"workfile/internal/workfile"
)

const (
	boardActivityLimit = 128
	boardActivityAge   = 24 * time.Hour
)

type boardChange struct {
	ticket, text, eventID string
	at                    time.Time
	state                 workfile.AttentionState
}

type boardCheckKey struct{ ticket, connection, record string }

type boardActivity struct {
	changes []boardChange
	checks  map[boardCheckKey]string
	focus   *boardChange
}

func (a *boardActivity) add(change boardChange) {
	if slices.ContainsFunc(a.changes, func(old boardChange) bool {
		return old == change || change.eventID != "" && old.eventID == change.eventID && old.ticket == change.ticket
	}) {
		return
	}
	a.changes = append(a.changes, change)
	if len(a.changes) > boardActivityLimit {
		a.changes = a.changes[1:]
	}
}

func (a *boardActivity) observeListing(before, after []workfile.Listing, me string, now time.Time) {
	old := make(map[string]workfile.Listing, len(before))
	for _, ticket := range before {
		old[ticket.Key] = ticket
	}
	for _, ticket := range after {
		previous, known := old[ticket.Key]
		delete(old, ticket.Key)
		if known && previous.State != ticket.State {
			a.add(boardChange{ticket: ticket.Key, text: boardActivityStage(previous) + " → " + boardActivityStage(ticket), at: now})
		}
		if me != "" && ticket.AssigneeID == me && previous.AssigneeID != me {
			a.add(boardChange{ticket: ticket.Key, text: "Assigned to you", at: now})
		}
	}
	for id := range a.checks {
		if _, removed := old[id.ticket]; removed {
			delete(a.checks, id)
		}
	}
}

func boardActivityStage(ticket workfile.Listing) string {
	if ticket.State == "" {
		return "Unmapped"
	}
	return boardStateTitle(ticket.State)
}

func (a *boardActivity) observeChecks(ticket workfile.Ticket, now time.Time) {
	for _, conn := range workfile.SortedKeys(ticket.Records) {
		for _, record := range ticket.Records[conn] {
			if !prOpen(record) || record.Unavailable["state"] != "" || record.Unavailable["checks"] != "" {
				continue
			}
			id := boardCheckKey{ticket.Key, conn, record.ID}
			checks, _ := record.Facts["checks"].(string)
			switch checks {
			case "pending", "failure", "success":
			default:
				continue
			}
			before, known := a.checks[id]
			a.checks[id] = checks
			if !known || before == checks {
				continue
			}
			label := workfile.PRLabel(record.ID)
			switch checks {
			case "failure":
				a.add(boardChange{ticket: ticket.Key, text: "Checks failed on " + label, at: now, state: workfile.NeedsMe})
			case "success":
				a.add(boardChange{ticket: ticket.Key, text: "Checks passed on " + label, at: now, state: workfile.ReadyToMove})
			}
		}
	}
}

func (a *boardActivity) observeReviews(d inboxData) {
	for _, event := range d.events {
		var state workfile.AttentionState
		switch event.Kind {
		case workfile.ActivityApproved:
			state = workfile.ReadyToMove
		case workfile.ActivityChangesRequested:
			state = workfile.NeedsMe
		default:
			continue
		}
		who := clean(event.Who)
		if who == "" {
			who = clean(d.names[event.WhoID])
		}
		for _, work := range d.work {
			if touches(work, event) {
				text := event.Summary(who, workfile.PRLabel(event.PR), 1)
				a.add(boardChange{ticket: work.Listing.Key, text: text, at: event.At, state: state, eventID: event.Key()})
			}
		}
	}
}

func (m *trackerModel) boardActivityRows() int {
	if !m.loaded || !m.showingBoard() || !m.shownView().custom.Activity {
		return 0
	}
	// Leave room for the lane headings and the visible part of a ticket card.
	return max(0, min(3, m.height-trackerHeaderRows-trackerFooterRows-13))
}

func (m *trackerModel) visibleBoardChanges(limit int) []boardChange {
	if limit == 0 {
		return nil
	}
	visible := make(map[string]bool, len(m.list.VisibleItems()))
	for _, item := range m.list.VisibleItems() {
		visible[item.(ticketItem).Key] = true
	}
	since := m.now().Add(-boardActivityAge)
	var changes []boardChange
	for _, change := range slices.Backward(m.activity.changes) {
		if visible[change.ticket] && !change.at.Before(since) {
			changes = append(changes, change)
		}
	}
	slices.SortStableFunc(changes, func(a, b boardChange) int { return b.at.Compare(a.at) })
	return changes[:min(limit, len(changes))]
}

func (m *trackerModel) boardActivitySelection(changes []boardChange) int {
	if m.activity.focus == nil {
		return -1
	}
	return max(0, slices.Index(changes, *m.activity.focus))
}

func (m *trackerModel) boardActivityLines() []string {
	limit := m.boardActivityRows()
	if limit == 0 {
		return nil
	}
	changes := m.visibleBoardChanges(limit)
	selected := m.boardActivitySelection(changes)
	width := m.width - 6 // one cell each for the outer inset, border and padding
	title, hint := "Recent activity", ""
	if width < 20 {
		title = "Activity"
	}
	if len(changes) > 0 {
		hint = "a focus"
		if selected >= 0 {
			hint = "↑↓ · ↵ jump · esc"
		}
		if ansi.StringWidth(title)+2+ansi.StringWidth(hint) > width {
			hint = "a"
			if selected >= 0 {
				hint = "↵"
			}
		}
	}
	lines := []string{alignPair(m.t.bold(title), m.t.dim(hint), width)}
	if len(changes) == 0 {
		lines = append(lines, ansi.Truncate(m.t.dim("No recent changes"), width, "…"))
	}
	for i, change := range changes {
		marker := "  "
		if i == selected {
			marker = "▸ "
		}
		left := marker + m.t.bold(clean(change.ticket)) + " " + m.boardPaint(change.state, clean(change.text))
		clock := ""
		if ansi.StringWidth(left)+7 <= width {
			clock = m.t.dim(change.at.Local().Format("15:04"))
		}
		lines = append(lines, alignPair(left, clock, width))
	}
	border := lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1)
	return strings.Split(border.Render(strings.Join(lines, "\n")), "\n")
}

func (m *trackerModel) boardActivityKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if m.activity == nil || m.activity.focus == nil && msg.String() != "a" {
		return false, nil
	}
	changes := m.visibleBoardChanges(m.boardActivityRows())
	if len(changes) == 0 {
		m.activity.focus = nil
		return false, nil
	}
	at := m.boardActivitySelection(changes)
	if at < 0 {
		m.activity.focus = &changes[0]
		m.tabFocus = false
		return true, nil
	}
	switch msg.String() {
	case "up":
		m.activity.focus = &changes[max(0, at-1)]
	case "down":
		m.activity.focus = &changes[min(len(changes)-1, at+1)]
	case "enter":
		m.activity.focus = nil
		for i, item := range m.list.VisibleItems() {
			if item.(ticketItem).Key == changes[at].ticket {
				m.list.Select(i)
				return true, tea.Batch(m.follow(), m.pumpChecks())
			}
		}
	case "a", "esc":
		m.activity.focus = nil
	default:
		m.activity.focus = nil
		return false, nil
	}
	return true, nil
}
