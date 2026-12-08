package cli

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"workfile/internal/workfile"
)

func boardStateTitle(state string) string {
	words := strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(clean(state)))
	for i, word := range words {
		letters := []rune(word)
		letters[0] = unicode.ToUpper(letters[0])
		words[i] = string(letters)
	}
	return strings.Join(words, " ")
}

func (m *trackerModel) boardPaint(state workfile.AttentionState, text string) string {
	if !m.t.color || m.shownView().custom.Attention == "icons" {
		return text
	}
	return attentionStyle(state, lipgloss.NewStyle().Faint(true)).Render(text)
}

func boardPRNumber(id string, records []workfile.Record) string {
	number := workfile.PRLabel(id)
	matches := 0
	for _, record := range records {
		if workfile.PRLabel(record.ID) == number {
			matches++
		}
	}
	if matches == 1 {
		return number
	}
	return id
}

// boardPRTags fits complete tags on one row and reserves room for the overflow count.
func (m *trackerModel) boardPRTags(records []workfile.Record, actions []workfile.WorkAction, width int) string {
	var tags []string
	remaining := width
	attention := m.shownView().custom.Attention
	for i, record := range records {
		room := remaining
		if hidden := len(records) - i - 1; hidden > 0 {
			room -= len(fmt.Sprintf(" +%d", hidden))
		}
		action, _ := primaryPRAction(actions, record.ID, record.URL)
		icon, label, colour := pullRequestStatus(record, action)
		if !m.t.color {
			icon = label
		}
		prefix := icon + " "
		if attention == "off" {
			prefix = ""
		}
		id := shortRecordID(record.ID, records)
		idRoom := room - ansi.StringWidth(prefix) - 2
		if idRoom < 1 {
			break
		}
		if ansi.StringWidth(id) > idRoom {
			id = boardPRNumber(id, records)
			if ansi.StringWidth(id) > idRoom {
				break
			}
		}
		body := prefix + m.v.link(id, record.URL)
		tag := "[" + body + "]"
		if m.t.color {
			// Rounded Powerline caps use the same colour as the tag's fill.
			fill, ink := lipgloss.ANSIColor(8), lipgloss.ANSIColor(15)
			if colour != 0 && attention != "off" && attention != "icons" {
				fill, ink = lipgloss.ANSIColor(colour), lipgloss.ANSIColor(0)
			}
			tag = m.t.roundedTag(body, fill, ink)
		}
		tags = append(tags, tag)
		remaining -= ansi.StringWidth(tag) + 1
	}
	if hidden := len(records) - len(tags); hidden > 0 {
		tags = append(tags, m.t.dim(fmt.Sprintf("+%d", hidden)))
	}
	return strings.Join(tags, " ")
}

func boardCardLines(text, first, rest string, width int) []string {
	lines := fit(text, first, rest, width)
	if len(lines) > 2 {
		return []string{lines[0], ansi.Truncate(lines[1]+" "+strings.TrimSpace(lines[2]), width, "…")}
	}
	return lines
}

// boardTile gives the title and primary action up to two rows each.
// The ticket reader and plain report show the full evidence.
func (m *trackerModel) boardTile(item ticketItem, selected bool, width, height int) []string {
	inner := max(1, width-4)
	result := m.nextActions(item.Key)
	showAttention := m.shownView().custom.Attention != "off"
	head := m.t.bold(m.v.link(clean(item.Key), clean(item.URL)))
	r := m.ticketReads.byKey[item.Key]
	if showAttention && result.State == workfile.Waiting {
		age := m.boardWaitAge(item.Key, r)
		if age != "" && ansi.StringWidth(head)+2+ansi.StringWidth(age) <= inner {
			head = alignPair(head, m.boardPaint(workfile.Waiting, age), inner)
		}
	}
	lines := []string{ansi.Truncate(head, inner, "…")}
	if title := strings.TrimSpace(clean(item.Title)); title != "" {
		lines = append(lines, boardCardLines(title, "", "", inner)...)
	}

	footer, icon := clean(result.Summary), attentionIcon(result.State, m.t.color)
	if footer == workfile.ResolveReviewThreads {
		footer = "Resolve review threads"
	}
	var tags string
	if r == nil || !r.policyDone() {
		footer = "PRs not checked"
		if r != nil && r.policyStarted {
			footer, icon = "Checking PRs…", attentionIcon(workfile.Waiting, m.t.color)
		}
	} else if r.policyErr != nil || r.policy == nil {
		footer = "Cannot check PRs"
	} else {
		var records []workfile.Record
		for _, provider := range workfile.SortedKeys(r.policy.Ticket.Records) {
			records = append(records, r.policy.Ticket.Records[provider]...)
		}
		primary := primaryBoardAction(result)
		isTarget := func(record workfile.Record) bool {
			return record.ID == primary.Target && record.URL == primary.URL
		}
		// The first chip identifies the action's PR even in a narrow lane.
		priority := func(record workfile.Record) int {
			if isTarget(record) {
				return -1
			}
			action, count := primaryPRAction(result.Actions, record.ID, record.URL)
			if count == 0 {
				return 5
			}
			return actionRank(action.State)
		}
		slices.SortStableFunc(records, func(a, b workfile.Record) int { return priority(a) - priority(b) })
		tags = m.boardPRTags(records, result.Actions, inner)
		if primary.Target != "" && primary.Target != item.Key {
			id := boardPRNumber(shortRecordID(primary.Target, records), records)
			target := clean(primary.URL)
			if primary.Fact == "checks" && trackerWebURL(primary.ChecksURL) {
				target = primary.ChecksURL
			}
			hasTargetTag := len(records) > 0 && isTarget(records[0]) && tags != "" && !strings.HasPrefix(ansi.Strip(tags), "+")
			if hasTargetTag && ansi.StringWidth(icon+" "+footer+" on "+id) > inner {
				footer = m.v.link(footer, target)
			} else {
				footer += " on " + m.v.link(id, target)
			}
		}
	}
	if tags != "" {
		lines = append(lines, "", tags)
	}
	if showAttention {
		lines = append(lines, "")
		prefix, indent := "", ""
		if icon != "" {
			prefix, indent = icon+" ", "  "
		}
		for _, line := range boardCardLines(footer, prefix, indent, inner) {
			if result.State == workfile.NeedsMe {
				line = m.t.render(line, func(style lipgloss.Style) lipgloss.Style {
					if m.shownView().custom.Attention != "icons" {
						style = attentionStyle(result.State, style)
					}
					return style.Bold(true)
				})
			} else {
				line = m.boardPaint(result.State, line)
			}
			lines = append(lines, line)
		}
		if count := len(result.Actions) - 1; count > 0 {
			label := "actions"
			if count == 1 {
				label = "action"
			}
			lines = append(lines, m.t.dim(fmt.Sprintf("+%d more %s", count, label)))
		}
	}
	// Keep the gaps between content groups if the lane is too short for
	// padding above and below the card.
	if len(lines)+2 <= height {
		lines = append(append([]string{""}, lines...), "")
	}

	panel, padding, contentWidth := m.boardTheme, "  ", width
	if selected {
		panel, padding, contentWidth = m.boardSelectedTheme, " ", width-1
	}
	for i, line := range lines {
		lines[i] = (theme{}).onPanel(padding+ansi.Truncate(line, inner, "…"), contentWidth)
	}
	if selected {
		border := lipgloss.NewStyle().Border(lipgloss.Border{Left: "▌"}, false, false, false, true)
		lines = strings.Split(border.Render(strings.Join(lines, "\n")), "\n")
	}
	for i, line := range lines {
		lines[i] = panel.onPanel(line, width)
	}
	return append(lines, "") // breathing room between cards
}
