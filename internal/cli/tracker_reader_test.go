package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"workfile/internal/workfile"
)

func readerFixture(f *fakeSource) *fakeSource {
	heading := func(text string) workfile.Block {
		return workfile.Block{Kind: workfile.BlockHeading, Level: 2, Spans: []workfile.Span{{Text: text}}}
	}
	body := []workfile.Block{heading("Summary")}
	body = append(body, para(strings.Repeat("A long first section. ", 100))...)
	body = append(body, heading("Technical"))
	body = append(body, para("Read all region names together.")...)
	body = append(body, para(strings.Repeat("More implementation detail. ", 100))...)
	f.details["APP-1"] = workfile.Detail{
		Key: "APP-1", Body: body,
		Comments: []workfile.Comment{{Author: "Bob", Body: para("Keep the ordering the same.")}},
	}
	return f
}

func TestTrackerReaderFitsPlainAndScrollsToComments(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, width := range []int{40, 60} {
		d := driveTracker(t, readerFixture(trackerSource()), width, 26)
		d.press("enter")
		d.refuses("Ticket · reading", "tab to list")
		d.wants("Story", "To Do", "Alice", "w workfile")
		d.press("down", "down")
		d.refuses("Ticket preview", "APP-2", "\x1b", "0%", "On this ticket")
		offset := d.m.pane.YOffset()
		if offset == 0 {
			t.Fatal("the ticket did not scroll")
		}
		d.press("w")
		d.refuses("Workfile · reading")
		d.wants("Next action")
		d.press("w")
		if d.m.pane.YOffset() != offset {
			t.Fatal("returning from Workfile lost the ticket position")
		}
		for !d.m.pane.AtBottom() {
			before := d.m.pane.YOffset()
			d.press("f")
			if d.m.pane.YOffset() == before {
				t.Fatal("page down did not move toward the comments")
			}
		}
		d.wants("Comments (1)", "Keep the ordering the same.")
		d.refuses("\x1b")
		d.check()
		d.press("esc")
		d.wants("APP-2", "↑↓ move")
	}
}

func TestTrackerBoardReaderPinsMetadataAndKeepsWorkfileInView(t *testing.T) {
	d := driveWithSettings(t, readerFixture(boardSource()), 140, 30, graphics{}, options{}, boardSettings())
	d.m.t = newTheme(true, "")
	d.m.v.color, d.m.v.links = true, true
	d.press("enter")
	d.wants("Story", "To Do", "Alice", "Next action")
	header := strings.Join(d.m.previewHeader, "\n")
	rows := strings.Split(ansi.Strip(d.screen()), "\n")
	if !strings.HasPrefix(rows[0], ticketIndent+"Board") ||
		!strings.HasPrefix(rows[trackerHeaderRows], trackerInset+"Fix redirect loop") {
		t.Fatal("the title should start directly beneath the navigation divider")
	}
	if !strings.HasSuffix(header, "\n") {
		t.Fatal("the blank row after the metadata should be pinned")
	}
	if line, _, _ := strings.Cut(d.m.side.View(), "\n"); strings.TrimSpace(ansi.Strip(line)) != "Next action" {
		t.Fatalf("Workfile should start on the first row below the pinned heading: %q", line)
	}
	d.refuses("│")
	d.press("down", "down", "down")
	if header != strings.Join(d.m.previewHeader, "\n") || d.m.side.YOffset() != 0 {
		t.Fatal("scrolling the ticket moved the identity or Workfile")
	}
	d.wants("Next action")
	d.refuses("On this ticket", "g jump")
	d.check()
	d.press("esc")
	d.wants("Board", "▌")
}

func TestTrackerReaderMetadataDoesNotInheritPolicyStatus(t *testing.T) {
	d := colourTickets(t, trackerSource(), 140, 30)
	d.m.overview = false
	d.press("enter")
	const metadata = "APP-1  Story  To Do  Alice"
	read := d.m.ticketReads.byKey[d.m.current]
	var original string
	for _, tc := range []struct {
		checks []workfile.Check
		err    error
	}{
		{nil, nil},
		{[]workfile.Check{{Outcome: "fail"}}, nil},
		{nil, errors.New("unavailable")},
	} {
		read.policy = &workfile.Assessment{Routes: []workfile.RouteAssessment{{To: "doing", Checks: tc.checks}}}
		read.policyErr = tc.err
		d.m.fill(false)
		header := strings.Join(d.m.previewHeader, "\n")
		if !strings.Contains(ansi.Strip(header), metadata) || !strings.Contains(header, "  To Do  ") {
			t.Fatalf("expected neutral Jira metadata: %q", header)
		}
		if original != "" && header != original {
			t.Fatalf("policy changed the ticket header:\n%q\n%q", original, header)
		}
		original = header
	}
}

func TestTrackerListPreviewAndReaderShareTheFullWidthTicketHeading(t *testing.T) {
	f := trackerSource()
	const title = "Alert watchlist traders to third-country duty rate changes for goods on their saved watchlists"
	f.listing[0].Title = title
	d := colourTickets(t, f, 140, 30)
	left, _ := d.m.columns()
	if ansi.StringWidth(title) <= left {
		t.Fatal("test title must be wider than the description pane")
	}
	d.wants(title)
	preview := slices.Clone(d.m.previewHeader)
	if len(preview) < 3 || strings.TrimSpace(ansi.Strip(preview[0])) != title ||
		strings.TrimSpace(preview[1]) != "" ||
		!strings.Contains(ansi.Strip(preview[2]), "APP-1  Story  To Do  Alice") {
		t.Fatalf("expected the full-width title, a blank row, then metadata: %q", preview)
	}
	d.check()
	d.press("enter")
	if !slices.Equal(preview, d.m.previewHeader) {
		t.Fatalf("preview and reader rendered different ticket headings:\n%q\n%q", preview, d.m.previewHeader)
	}
	d.check()
}
