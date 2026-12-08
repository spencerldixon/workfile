package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"workfile/internal/workfile"
)

func TestTrackerBoardCompactCardsKeepAttentionVisible(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	d := driveWithSettings(t, boardSource(), 100, 24, graphics{}, options{}, boardSettings())
	item, _ := d.m.selected()
	ticket := fixtureTicket(item.Key, "doing", strings.Repeat("Description. ", 20))
	ticket.Records = map[string][]workfile.Record{"github": {}}
	for i := 1; i <= 5; i++ {
		record := workfile.Record{ID: fmt.Sprintf("example/app#%d", i), URL: fmt.Sprintf("https://example.com/pr/%d", i), Facts: workfile.Facts{"state": "merged"}}
		if i == 5 {
			record.Facts = workfile.Facts{"state": "open", "author": "example-bob", "mergeable": "conflicting", "checks": "success"}
		}
		ticket.Records["github"] = append(ticket.Records["github"], record)
	}
	d.m.who = map[string]string{"github": "example-bob", "jira": "example-bob"}
	assessment := d.m.e.w.Assess(ticket)
	d.m.ticketReads.byKey[item.Key] = &ticketRead{policy: &assessment}
	before := len(d.m.e.client.(*fakeSource).policyReads)
	for _, tc := range []struct {
		width  int
		hidden string
	}{{24, "+4"}, {36, "+3"}, {60, "+2"}} {
		width := tc.width
		lines := d.m.boardTile(item, true, width, d.height)
		// The action may wrap to a second row rather than lose its words.
		if len(lines) > 11 {
			t.Fatalf("card is %d lines tall", len(lines))
		}
		card := strings.Join(lines, "\n")
		if head := strings.TrimSpace(ansi.Strip(lines[1])); strings.ContainsAny(head, "✗✓‼!·") {
			t.Fatalf("key row repeats the action icon: %q", head)
		}
		for _, want := range []string{"▌", "[Conflict app#5]", tc.hidden} {
			if !strings.Contains(card, want) {
				t.Fatalf("missing %q:\n%s", want, card)
			}
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Fatalf("overflow: %q", line)
			}
		}
		if strings.Contains(card, "https://") || strings.Contains(card, "example/app#") {
			t.Fatal("compact card leaked long URLs or owner prefixes")
		}
	}
	if len(d.m.e.client.(*fakeSource).policyReads) != before {
		t.Fatal("drawing read provider data")
	}
}

func TestTrackerBoardPRTagsShowCachedStatus(t *testing.T) {
	d := driveWithSettings(t, boardSource(), 100, 30, graphics{}, options{}, boardSettings())
	records := []workfile.Record{
		{ID: "app#42", URL: "https://example.com/app/pull/42", Facts: workfile.Facts{"state": "open", "checks": "pending"}},
		{ID: "api#18", Facts: workfile.Facts{"state": "open", "review_requests": []string{"example-alice"}}},
		{ID: "web#73", Facts: workfile.Facts{"state": "merged"}},
		{ID: "app#91", Facts: workfile.Facts{"state": "open", "checks": "failure"}, Unavailable: map[string]string{"checks": "Unavailable"}},
		{ID: "api#20", Facts: workfile.Facts{"state": "open", "checks": "failure"}},
		{ID: "web#22", Facts: workfile.Facts{"state": "open", "checks": "success"}},
		{ID: "web#24", Facts: workfile.Facts{"state": "open", "checks": "success", "review_requests": []string{"example-bob"}}},
	}
	actions := []workfile.WorkAction{{State: workfile.NeedsMe, Target: "web#24", Fact: "review"}}
	d.m.t = newTheme(false, "")
	plain := "[CI pending app#42] [Review pending api#18] [Merged web#73] [Open app#91] [CI failed api#20] [CI passed web#22] [Action needed web#24]"
	if got := d.m.boardPRTags(records, actions, 150); got != plain {
		t.Fatalf("plain tags = %q, want %q", got, plain)
	}
	d.m.t, d.m.v.color = newTheme(true, ""), true
	d.m.e.tracker.Views[0].Attention = "color"
	got := d.m.boardPRTags(records, actions, 150)
	for _, want := range []string{"38;5;3m", "48;5;3m󰔛 ", "48;5;3m󰆉 api#18", "48;5;2m web#73", "48;5;8m app#91", "48;5;1m󰅖 api#20", "48;5;2m󰄬 web#22", "48;5;1m! web#24", "", records[0].URL} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in tags %q", want, got)
		}
	}
	d.m.e.tracker.Views[0].Attention = "icons"
	if got := d.m.boardPRTags(records, actions, 150); !strings.Contains(got, "48;5;8m󰆉 api#18") || strings.Contains(got, "48;5;3m") {
		t.Fatalf("icons mode lost icons or added colour: %q", got)
	}
	d.m.e.tracker.Views[0].Attention = "off"
	if got := ansi.Strip(d.m.boardPRTags(records, actions, 150)); got != "app#42 api#18 web#73 app#91 api#20 web#22 web#24" {
		t.Fatalf("off mode should show PR IDs: %q", got)
	}
}

func TestTrackerBoardCardSpacesTitleTagsAndAction(t *testing.T) {
	d := driveWithSettings(t, boardSource(), 100, 30, graphics{}, options{}, boardSettings())
	item, _ := d.m.selected()
	item.Title = "Fix redirect loop"
	ticket := fixtureTicket(item.Key, "doing", "short")
	ticket.Records = map[string][]workfile.Record{"github": {
		{ID: "example/app#1", Facts: workfile.Facts{"state": "open", "author": "example-bob", "checks": "failure"}},
		{ID: "example/api#2", Facts: workfile.Facts{"state": "merged"}},
	}}
	assessment := d.m.e.w.Assess(ticket)
	d.m.ticketReads.byKey[item.Key] = &ticketRead{policy: &assessment}
	d.m.who = map[string]string{"github": "example-bob"}
	lines := d.m.boardTile(item, false, 36, d.height)
	if strings.TrimSpace(lines[0]) != "" || strings.TrimSpace(lines[len(lines)-2]) != "" || lines[len(lines)-1] != "" {
		t.Fatalf("missing card padding or external gap: %q", lines)
	}
	card := strings.Join(lines, "\n")
	if strings.Contains(card, ">") || strings.ContainsAny(card, "▌┌│┘") {
		t.Fatal("unselected cards must remain borderless")
	}
	action := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "Fix failing checks on #1") })
	if action != 6 || strings.TrimSpace(lines[5]) != "" ||
		strings.TrimSpace(lines[3]) != "" || !strings.Contains(lines[4], "app#1") || !strings.Contains(lines[4], "api#2") {
		t.Fatalf("expected title, blank row, PR tags, blank row, then action:\n%s", card)
	}
	compact := d.m.boardTile(item, false, 36, len(lines)-3)
	if !slices.Equal(compact[:len(compact)-1], lines[1:len(lines)-2]) {
		t.Fatal("short board should drop outer padding and keep both interior gaps")
	}
	ticket.Records = nil
	assessment = d.m.e.w.Assess(ticket)
	d.m.ticketReads.byKey[item.Key] = &ticketRead{policy: &assessment}
	withoutPRs := d.m.boardTile(item, false, 36, d.height)
	if len(withoutPRs) < 7 || strings.TrimSpace(withoutPRs[3]) != "" ||
		slices.ContainsFunc(withoutPRs[4:len(withoutPRs)-2], func(line string) bool { return strings.TrimSpace(line) == "" }) ||
		strings.Contains(strings.Join(withoutPRs, "\n"), "No linked PRs") {
		t.Fatalf("cards without PRs need exactly one gap below the title:\n%s", strings.Join(withoutPRs, "\n"))
	}
}

func TestTrackerBoardCardShowsAdditionalActionsBelowTheMainAction(t *testing.T) {
	d := driveWithSettings(t, boardSource(), 60, 24, graphics{}, options{}, boardSettings())
	item, _ := d.m.selected()
	item.Title = "Improve retry handling when an export times out during validation and recover the saved settings when the user tries again"
	ticket := fixtureTicket(item.Key, "doing", "short")
	ticket.Records = map[string][]workfile.Record{"github": {
		{ID: "example/app#47", Facts: workfile.Facts{"state": "open", "author": "example-bob", "checks": "failure"}},
		{ID: "example/api#48", Facts: workfile.Facts{"state": "open", "author": "example-bob", "checks": "pending"}},
	}}
	assessment := d.m.e.w.Assess(ticket)
	d.m.ticketReads.byKey[item.Key] = &ticketRead{policy: &assessment}
	d.m.who["github"] = "example-bob"

	lines := d.m.boardTile(item, false, 46, d.height)
	if !strings.Contains(lines[2], "Improve retry handling") || !strings.HasSuffix(strings.TrimSpace(lines[3]), "…") {
		t.Fatalf("expected a two-line title:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[5], "[CI failed app#47]") || !strings.Contains(lines[5], "[CI pending api#48]") ||
		strings.Contains(lines[5], "more action") || strings.TrimSpace(lines[6]) != "" ||
		!strings.Contains(lines[7], "✗ Fix failing checks on #47") || !strings.Contains(lines[8], "more actions") {
		t.Fatalf("expected tags, blank row, main action, then the additional action count:\n%s", strings.Join(lines, "\n"))
	}
	d.m.t = newTheme(true, "")
	colored := strings.Join(d.m.boardTile(item, false, 46, d.height), "\n")
	if !strings.Contains(colored, "\x1b[1;38;5;1m") {
		t.Fatalf("primary action should be bold red: %q", colored)
	}
}

func TestTrackerBoardWaitingAgeNeedsRepeatedEvidenceAndResets(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	d := driveWithSettings(t, inboxSource(1), 40, 24, graphics{}, options{}, boardSettings())
	now := syncClock(d)
	item, _ := d.m.selected()
	d.m.who["github"] = "example-bob"
	record := workfile.Record{ID: "web#42", Head: "revision-one", Facts: workfile.Facts{
		"state": "open", "author": "example-bob", "checks": "pending",
	}}
	report := func(err error) {
		d.m.ticketReads.invalidatePolicy(d.m.ctx)
		read := d.m.ticketReads.ensure(d.m.ctx, item.Key)
		ticket := workfile.Ticket{Key: item.Key, State: item.State, Records: map[string][]workfile.Record{"github": {record}}}
		d.send(ticketPolicyMsg{read, workfile.Assessment{Ticket: ticket}, err})
	}
	report(nil)
	d.refuses("m waiting", "h waiting")
	*now = now.Add(2 * time.Hour)
	d.refuses("≥2h waiting")
	report(nil)
	d.wants("Waiting for checks on #42", "≥2h waiting")
	header := strings.TrimSpace(strings.TrimPrefix(ansi.Strip(d.m.boardTile(item, true, 36, d.height)[1]), "▌"))
	if !strings.HasPrefix(header, item.Key) || !strings.HasSuffix(header, "≥2h waiting") {
		t.Fatalf("waiting age belongs in the key row: %q", header)
	}
	record.Head = "revision-two"
	report(nil)
	d.refuses("≥2h waiting")
	*now = now.Add(3 * time.Minute)
	report(nil)
	d.wants("≥3m waiting")
	report(errors.New("unavailable"))
	d.refuses("≥3m waiting")
	*now = now.Add(time.Hour)
	report(nil)
	d.refuses("≥1h waiting")

	record.Facts["checks"] = "success"
	record.Facts["approvals"] = []workfile.Actor{}
	record.Facts["review_requests"] = []string{"example-alice", "example-charlie"}
	report(nil)
	*now = now.Add(5 * time.Minute)
	record.Facts["review_requests"] = []string{"example-charlie", "example-alice"}
	report(nil)
	d.wants("≥5m waiting")
	record.Facts["review_requests"] = []string{"example-alice"}
	report(nil)
	d.refuses("≥5m waiting")
}

func TestTrackerBoardSelectedBorderOnlyMarksCurrentCard(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, width := range []int{40, 60, 140} {
		d := driveWithSettings(t, boardSource(), width, 40, graphics{}, options{}, boardSettings())
		for _, move := range []string{"", "right", "down", "left"} {
			if move != "" {
				d.press(move)
			}
			item, _ := d.m.selected()
			selected := d.m.boardTile(item, true, 30, d.height)
			ordinary := d.m.boardTile(item, false, 30, d.height)
			for _, line := range selected[:len(selected)-1] {
				if !strings.HasPrefix(line, "▌") || strings.ContainsAny(line, "┌│┘") || ansi.StringWidth(line) != 30 {
					t.Fatalf("missing full-height, width-safe border: %q", line)
				}
			}
			if selected[len(selected)-1] != "" {
				t.Fatal("border leaked into the gap between cards")
			}
			if strings.ContainsAny(strings.Join(ordinary, "\n"), "▌┌│┘") {
				t.Fatal("unselected card kept a border")
			}
			if strings.Contains(strings.Join(selected, "\n"), "selected") {
				t.Fatal("border should replace the selected label")
			}
			column, first, last, borderRows := -1, -1, -1, 0
			for row, line := range strings.Split(d.screen(), "\n") {
				if strings.Count(line, "▌") > 1 {
					t.Fatal("multiple cards have a selection bar")
				}
				at := strings.Index(line, "▌")
				if at < 0 {
					continue
				}
				cell := ansi.StringWidth(line[:at])
				if column >= 0 && cell != column {
					t.Fatal("border moved between columns within one frame")
				}
				if first == -1 {
					first = row
				}
				last = row
				column, borderRows = cell, borderRows+1
			}
			if borderRows < 4 || borderRows != last-first+1 {
				t.Fatalf("expected one contiguous side border:\n%s", d.screen())
			}
		}
	}
}

func TestTrackerBoardTicketKeysRemainBoldAfterStatusIcon(t *testing.T) {
	d := driveWithSettings(t, boardSource(), 100, 30, graphics{}, options{}, boardSettings())
	d.m.t.color = true
	item, _ := d.m.selected()
	for _, selected := range []bool{false, true} {
		card := strings.Join(d.m.boardTile(item, selected, 40, d.height), "\n")
		if !strings.Contains(card, "\x1b[1m"+item.Key) {
			t.Fatalf("ticket key inherited the icon reset instead of bold: %q", card)
		}
	}
}

func TestTrackerBoardStateTitles(t *testing.T) {
	for _, tc := range []struct{ state, want string }{
		{"blocked", "Blocked"}, {"in_progress", "In Progress"}, {"ready-for-review", "Ready For Review"}, {"QA", "QA"}, {"étude", "Étude"},
	} {
		if got := boardStateTitle(tc.state); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.state, got, tc.want)
		}
	}
}

func TestTrackerBoardCompactPRLabelKeepsItsNumber(t *testing.T) {
	d := driveWithSettings(t, boardSource(), 40, 24, graphics{}, options{}, boardSettings())
	item, _ := d.m.selected()
	ticket := fixtureTicket(item.Key, "doing", "short")
	ticket.Records = map[string][]workfile.Record{"github": {
		{ID: "example/example-long-api-service#9876", URL: "https://example.com/app/pull/9876",
			ChecksURL: "https://example.com/app/pull/9876/checks",
			Facts:     workfile.Facts{"state": "open", "author": "example-bob", "checks": "failure"}},
	}}
	assessment := d.m.e.w.Assess(ticket)
	d.m.ticketReads.byKey[item.Key] = &ticketRead{policy: &assessment}
	d.m.who = map[string]string{"github": "example-bob"}
	d.m.t, d.m.v.color = newTheme(true, ""), true
	card := strings.Join(d.m.boardTile(item, true, 24, d.height), "\n")
	plain := ansi.Strip(card)
	if !strings.Contains(plain, "󰅖 #9876") || !strings.Contains(plain, "Fix failing checks") ||
		strings.Count(plain, "#9876") != 1 || !strings.Contains(card, "https://example.com/app/pull/9876/checks") {
		t.Fatalf("expected the checks link on the action and the PR number on the chip:\n%s", plain)
	}
}

func TestTrackerBoardNarrowReviewCardKeepsActionAndTwoPRChips(t *testing.T) {
	d := driveWithSettings(t, boardSource(), 60, 24, graphics{}, options{}, boardSettings())
	item, _ := d.m.selected()
	item.Title = "Alert traders to changes in duty rates and explain how the new rates apply"
	ticket := fixtureTicket(item.Key, "doing", "short")
	ticket.Records = map[string][]workfile.Record{"github": {
		{ID: "example/web#51", URL: "https://example.com/web/pull/51", Facts: workfile.Facts{"state": "merged"}},
		{ID: "example/web#42", URL: "https://example.com/web/pull/42", UnresolvedReviewThreads: true,
			Facts: workfile.Facts{"state": "open", "author": "example-bob", "checks": "success"}},
	}}
	assessment := d.m.e.w.Assess(ticket)
	d.m.ticketReads.byKey[item.Key] = &ticketRead{policy: &assessment}
	d.m.who["github"] = "example-bob"
	d.m.t, d.m.v.color = newTheme(true, ""), true

	card := d.m.boardTile(item, true, 29, 10)
	action := slices.IndexFunc(card, func(line string) bool {
		return strings.Contains(ansi.Strip(line), "Resolve review threads")
	})
	if action < 2 || !strings.Contains(card[action], "https://example.com/web/pull/42") {
		t.Fatalf("expected a single action row linked to its PR:\n%s", strings.Join(card, "\n"))
	}
	tagRow := slices.IndexFunc(card[:action], func(line string) bool {
		return strings.Contains(ansi.Strip(line), "web#51")
	})
	if tagRow < 0 {
		t.Fatalf("expected both PR tags above the action:\n%s", strings.Join(card, "\n"))
	}
	chips := ansi.Strip(card[tagRow])
	first, second := strings.Index(chips, "web#42"), strings.Index(chips, "web#51")
	if first < 0 || second <= first || strings.Count(ansi.Strip(strings.Join(card, "\n")), "#42") != 1 {
		t.Fatalf("expected the action's PR chip first, with both PRs on one row: %q", chips)
	}
}

func TestTrackerBoardDesignHasAlignedCountsAndQuietChrome(t *testing.T) {
	f := inboxSource(4)
	d := driveWithSettings(t, f, 134, 24, graphics{}, options{}, boardSettings())
	d.m.e.w.Policy.States = []string{"doing", "review", "qa", "release"}
	d.m.e.w.Policy.Transitions = map[string]workfile.Transition{"doing": {To: []string{"review"}}, "review": {To: []string{"qa"}}, "qa": {To: []string{"release"}}, "release": {End: true}}
	d.m.all[1].State = "review"
	d.m.all[2].State = "review"
	d.m.all[3].State = "qa"
	d.run(d.m.showTickets())
	enableInbox(d)
	screen := d.screen()
	lines := strings.Split(screen, "\n")
	if !strings.Contains(lines[0], "Board") || strings.Contains(screen, "/ tracker") {
		t.Fatal("view navigation should be the first row")
	}
	if strings.Contains(screen, "Stages ") || strings.Contains(screen, "selected ·") || strings.Contains(screen, "Needs you\n") {
		t.Fatal("old instructional chrome remains")
	}
	d.wants("s scope", "Synced", "next", "r refresh", "web#1")
	if strings.Contains(strings.ToLower(screen), "nothing here") {
		t.Fatal("empty columns should be blank")
	}
	// Wider 30-column lanes, three-column gutters and two-column margins.
	for i, want := range []string{"Doing", "Review", "Qa", "Release"} {
		start := 2 + i*33
		lane := lines[trackerHeaderRows+1][start : start+30]
		if !strings.HasPrefix(lane, want) || lane[29] < '0' || lane[29] > '9' {
			t.Fatalf("misaligned lane header: %q", lane)
		}
	}
	if strings.TrimSpace(lines[trackerHeaderRows+2]) != "" {
		t.Fatal("state headings need a blank row before the ticket cards")
	}
	for _, line := range lines[trackerHeaderRows+2 : len(lines)-trackerFooterRows] {
		if strings.TrimSpace(ansi.Cut(line, 101, 131)) != "" {
			t.Fatal("the empty Release column must have no body content")
		}
	}
	if strings.Contains(screen, "https://") {
		t.Fatal("board should show compact PR links, not long addresses")
	}
	if !strings.Contains(screen, "Fix failing checks") {
		t.Fatal("short actions should fit in full, below the PR when necessary")
	}
}

func TestTrackerBoardSelectionTintsCardAndSideBorderFromOneTerminalReply(t *testing.T) {
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("WORKFILE_BACKGROUND", "")
	old := terminalBackground
	calls := 0
	terminalBackground = func() (uint8, uint8, uint8, bool) { calls++; return 20, 22, 26, true }
	defer func() { terminalBackground = old }()
	d := driveWithSettings(t, boardSource(), 60, 24, graphics{}, options{}, boardSettings())
	e := d.m.e
	e.view.color = true
	e.view.tint = &tintCache{}
	d.m = newTrackerModel(context.Background(), e)
	d.send(tea.WindowSizeMsg{Width: 60, Height: 24})
	d.run(d.m.Init())
	item, _ := d.m.selected()
	selected := d.m.boardTile(item, true, 36, d.height)
	ordinary := d.m.boardTile(item, false, 36, d.height)
	if d.m.boardTheme.bg == "" || d.m.boardTheme.bg == d.m.boardSelectedTheme.bg {
		t.Fatal("selection needs a distinct terminal-derived background")
	}
	background := "\x1b[" + d.m.boardSelectedTheme.bg + "m"
	for _, line := range selected[:len(selected)-1] {
		if !strings.HasPrefix(line, background+"▌") {
			t.Fatalf("side border was separated from the card fill: %q", line)
		}
	}
	if strings.Join(selected, "") == strings.Join(ordinary, "") {
		t.Fatal("selection is invisible")
	}
	d.press("right", "left")
	d.check()
	if calls != 1 {
		t.Fatalf("asked terminal %d times", calls)
	}
}

func TestTrackerBoardShowsSearchInHeader(t *testing.T) {
	d := driveWithSettings(t, inboxSource(3), 60, 24, graphics{}, options{}, boardSettings())
	enableInbox(d)
	d.refuses("All projects", "s change")
	d.press("/", "z")
	if !strings.Contains(d.m.navigation(), "/ z") {
		t.Fatal("empty search hid the filter")
	}
}
