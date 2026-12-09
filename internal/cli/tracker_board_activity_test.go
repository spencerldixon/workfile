package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"workfile/internal/workfile"
)

func TestTrackerBoardActivityFollowsChangesAndJumpsToCard(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, width := range []int{40, 60} {
		f := inboxSource(2)
		f.listing[1].AssigneeID = "example-alice"
		settings := boardSettings()
		settings.Views[0].Activity = true
		d := driveWithSettings(t, f, width, 24, graphics{}, options{}, settings)
		now := syncClock(d)
		enableInbox(d)
		d.wants("Recent activity", "No recent changes", "┌", "┘")
		if strings.Contains(d.m.View().Content, "\x1b") {
			t.Fatal("plain board contains terminal escapes")
		}

		*now = now.Add(time.Minute)
		f.listing = slices.Clone(f.listing)
		f.listing[0].State = "review"
		f.listing[1].State = "review"
		f.tickets[0].State = "review"
		f.records["APP-1"]["github"][0].Facts["checks"] = "success"
		d.press("r")
		d.wants("APP-1 Doing → Review", "APP-1 Checks passed on #1", "a focus")
		d.refuses("APP-2 Doing → Review")
		if d.m.current != "APP-1" {
			t.Fatal("sync lost the selected ticket when it moved stages")
		}

		*now = now.Add(time.Minute)
		f.listing = slices.Clone(f.listing)
		f.listing[1].AssigneeID = "example-bob"
		d.press("r")
		d.wants("APP-2 Assigned to you", "APP-1 Checks passed on #1")
		if f.listingReads != 3 || len(f.activityQueries) != 0 || len(f.detailReads) != 0 {
			t.Fatal("activity performed extra listing, activity or detail reads")
		}
		d.press("a", "down")
		d.wants("▸ APP-1")
		d.press("esc", "a", "enter")
		if d.m.current != "APP-2" || d.m.onTicket {
			t.Fatal("Enter on an update should select its card")
		}
		d.press("enter")
		d.refuses("Recent activity")
		d.press("esc")
		d.height = 16
		d.send(tea.WindowSizeMsg{Width: width, Height: d.height})
		d.refuses("Recent activity")
	}
}

func TestTrackerBoardActivityKeepsHistoryThroughFailedSyncAndReadsInboxReviews(t *testing.T) {
	f := inboxSource(1)
	settings := boardSettings()
	settings.Views[0].Activity = true
	d := driveWithSettings(t, f, 80, 24, graphics{}, options{}, settings)
	now := syncClock(d)
	enableInbox(d)
	d.m.inbox = newInboxModel(d.m.ctx, d.m.e, workfile.InboxSettings{}, workfile.NewInboxState())
	d.m.inbox.save = func(workfile.InboxState) error { return nil }
	review := workfile.Activity{Kind: workfile.ActivityApproved, Connection: "github", PR: "web#1", Who: "Charlie", At: *now}
	poll := inboxLoadedMsg{at: *now, work: []workfile.InboxWork{{Listing: f.listing[0], PRs: f.records["APP-1"]}}, events: []workfile.Activity{review}}
	d.send(poll)
	d.send(poll)
	d.wants("APP-1 Charlie approved #1")
	d.refuses("Inbox")
	if got := strings.Count(d.screen(), "Charlie approved #1"); got != 1 {
		t.Fatalf("wanted one review update, got %d", got)
	}

	f.listingErr = errors.New("provider unavailable")
	d.press("r")
	d.wants("Cannot sync tickets", "APP-1 Charlie approved #1")
	f.listingErr = nil
	d.press("r")
	d.wants("APP-1 Charlie approved #1")
	d.refuses("Checks failed on #1")
}
