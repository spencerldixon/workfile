package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"workfile/internal/workfile"
)

func previewDetail() workfile.Detail {
	return workfile.Detail{Key: "APP-1", Body: para("Description text"), CommentTotal: 3, Comments: []workfile.Comment{{
		Author: "Alice", Body: para("Root comment"), Replies: []workfile.Comment{{Author: "Bob", Body: para("Reply comment"), Replies: []workfile.Comment{{Author: "Charlie", Body: para("Nested comment")}}}},
	}}}
}

func TestTicketPreviewPanelsMatchAndCommentsFollowNesting(t *testing.T) {
	for _, width := range []int{40, 60} {
		const bg = "\x1b[48;5;236m"
		p := ticketPreview{t: newTheme(true, ""), panelTheme: newTheme(true, "48;5;236"), width: width, showComments: true}
		detail := previewDetail()
		detail.Comments[0].Replies[0].Body = para("Reply comment with a long line that wraps within the thread")
		rendered := p.sections(p.ticketBody(&ticketRead{detail: &detail}), width)
		plain := ansi.Strip(rendered)
		for _, want := range []string{
			"    Description", "    Description text", "    Alice", "    Root comment",
			"       󰑀 Bob", "         Reply comment",
			"          󰑀 Charlie", "            Nested comment",
		} {
			if !strings.Contains(plain, "\n"+want) {
				t.Fatalf("missing %q at width %d:\n%s", want, width, plain)
			}
		}
		for _, name := range []string{"Description", "Description text", "Alice", "Bob", "Charlie"} {
			for _, line := range strings.Split(rendered, "\n") {
				if strings.Contains(line, name) && (!strings.Contains(line, bg) || ansi.StringWidth(line) != width) {
					t.Fatalf("missing full-width background for %s: %q", name, line)
				}
			}
		}
		lines := strings.Split(rendered, "\n")
		for i, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Fatalf("%d-column preview overflowed: %q", width, line)
			}
			if strings.Contains(line, "Comments (3)") && (lines[i-1] != "" || !strings.Contains(lines[i-2], bg) || strings.Contains(plain, "─")) {
				t.Fatalf("expected one unshaded row between the description panel and comments at width %d", width)
			}
			if strings.Contains(line, "Alice") && (!strings.Contains(lines[i-1], bg) || strings.TrimSpace(ansi.Strip(lines[i-1])) != "") {
				t.Fatalf("missing shaded padding above comment at width %d", width)
			}
			if strings.Contains(line, "Root comment") && (!strings.Contains(lines[i+1], bg) || strings.TrimSpace(ansi.Strip(lines[i+1])) != "") {
				t.Fatalf("missing shaded padding below comment at width %d", width)
			}
		}
	}
}

func TestTicketPreviewPlainAndColour(t *testing.T) {
	for _, color := range []bool{false, true} {
		for _, width := range []int{40, 60} {
			p := ticketPreview{t: newTheme(color, ""), width: width, showComments: true, now: time.Now()}
			detail := previewDetail()
			rendered := p.sections(p.ticketBody(&ticketRead{detail: &detail}), width)
			plain := ansi.Strip(rendered)
			icon := "↳"
			if color {
				icon = "󰑀"
			}
			for _, want := range []string{"Description text", "Alice", "Root comment", icon + " Bob", "Reply comment", icon + " Charlie", "Nested comment"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("fallback lost %q", want)
				}
			}
			if !color && strings.Contains(rendered, "\x1b") {
				t.Fatal("NO_COLOR preview contained escapes")
			}
			if strings.Contains(rendered, "48;") {
				t.Fatal("invented a background without a terminal reply")
			}
		}
	}
}

func TestTicketDescriptionDistinguishesLinksAndCode(t *testing.T) {
	const url = "https://example.com/guide"
	detail := workfile.Detail{Body: []workfile.Block{
		{Kind: workfile.BlockParagraph, Quoted: true, Spans: []workfile.Span{{Text: "Guide", Link: url, Bold: true}, {Text: " and "}, {Text: "wf check", Code: true}}},
		{Kind: workfile.BlockCode, Spans: []workfile.Span{{Text: "wf status"}}},
	}}
	for _, width := range []int{40, 60} {
		p := ticketPreview{v: view{color: true}, t: newTheme(true, ""), panelTheme: newTheme(true, "48;5;236"), width: width}
		render := func() string { return p.sections(p.ticketBody(&ticketRead{detail: &detail}), width) }
		coloured := render()
		withoutPanelResets := strings.ReplaceAll(coloured, "\x1b[0m\x1b[48;5;236m", "\x1b[m")
		for _, want := range []string{
			terminalLink(lipgloss.NewStyle().Bold(true).Underline(true).UnderlineSpaces(true).Foreground(lipgloss.ANSIColor(6)).Render("Guide"), url),
			lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(5)).Render("wf check"),
			lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(5)).Render("wf status"),
		} {
			if !strings.Contains(withoutPanelResets, want) {
				t.Fatalf("missing style %q at width %d: %q", want, width, coloured)
			}
		}
		p.v.color, p.t, p.panelTheme = false, newTheme(false, ""), newTheme(false, "")
		plain := render()
		if strings.Contains(plain, "\x1b") || !strings.Contains(plain, url) || !strings.Contains(plain, "wf check") || !strings.Contains(plain, "wf status") {
			t.Fatalf("plain description lost link or code: %q", plain)
		}
		for _, text := range []string{coloured, plain} {
			for _, line := range strings.Split(text, "\n") {
				if ansi.StringWidth(line) > width {
					t.Fatalf("description overflowed at width %d: %q", width, line)
				}
			}
		}
	}
}

func TestWrappedCommentLinkExcludesPanelPadding(t *testing.T) {
	const first = "https://example.com/a-"
	const rest = "long-path-that-wraps"
	const url = first + rest
	detail := workfile.Detail{Comments: []workfile.Comment{{Author: "Alice", Body: []workfile.Block{{
		Kind: workfile.BlockParagraph,
		Spans: []workfile.Span{
			{Text: "Here is a link to the guide: "}, {Text: url, Link: url}, {Text: " for you."},
		},
	}}}}}
	p := ticketPreview{v: view{color: true}, t: newTheme(true, ""), panelTheme: newTheme(true, "48;5;236"), width: 60}
	rendered := p.sections(p.comments(detail), p.width)
	var fragments []string
	for _, line := range strings.Split(rendered, "\n") {
		_, linked, ok := strings.Cut(line, "\x1b]8;;"+url+"\x1b\\")
		if !ok {
			continue
		}
		label, _, closed := strings.Cut(linked, terminalLinkEnd)
		if !closed || !strings.HasSuffix(label, "\x1b[0m\x1b[48;5;236m") {
			t.Fatalf("underline and hyperlink must close before padding or following text: %q", line)
		}
		fragments = append(fragments, ansi.Strip(label))
	}
	if len(fragments) != 2 || fragments[0] != first || fragments[1] != rest {
		t.Fatalf("expected both URL fragments to be clickable, got %q", fragments)
	}
}

func TestTicketPreviewSortsOnlyItsCopyOfFlatComments(t *testing.T) {
	now := time.Now()
	detail := workfile.Detail{Comments: []workfile.Comment{
		{Author: "Unknown date"},
		{Author: "Oldest", Created: now.Add(-time.Hour)},
		{Author: "Newest first", Created: now},
		{Author: "Newest second", Created: now},
	}}
	p := ticketPreview{width: 60, now: now}
	rendered := p.sections(p.comments(detail), 60)
	last := -1
	for _, author := range []string{"Newest first", "Newest second", "Oldest", "Unknown date"} {
		if index := strings.Index(rendered, author); index > last {
			last = index
		} else {
			t.Fatalf("%q out of order or absent:\n%s", author, rendered)
		}
	}
	if detail.Comments[0].Author != "Unknown date" {
		t.Fatal("rendering changed the source comment order")
	}
}

func TestTrackerBoardAndListUseTheSameTicketPreview(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, width := range []int{40, 60, 140} {
		var texts []string
		for _, board := range []bool{false, true} {
			f := boardSource()
			f.details["APP-1"] = previewDetail()
			settings := workfile.TrackerSettings{}
			if board {
				settings = boardSettings()
			}
			d := driveWithSettings(t, f, width, 60, graphics{}, options{}, settings)
			if board {
				d.press("enter")
			}
			before := len(f.detailReads) + len(f.policyReads)
			texts = append(texts, d.pane())
			d.send(tea.WindowSizeMsg{Width: width, Height: 60})
			d.check()
			if len(f.detailReads)+len(f.policyReads) != before {
				t.Fatal("drawing the shared preview fetched data")
			}
		}
		if texts[0] != texts[1] {
			t.Fatalf("board and list ticket views diverged at %d columns", width)
		}
	}
}

func TestTrackerPanelBackgroundQueriesTerminalOnce(t *testing.T) {
	t.Setenv("WORKFILE_BACKGROUND", "")
	original := terminalBackground
	calls := 0
	terminalBackground = func() (uint8, uint8, uint8, bool) { calls++; return 18, 20, 22, true }
	defer func() { terminalBackground = original }()
	d := driveWithSettings(t, boardSource(), 100, 60, graphics{}, options{}, boardSettings())
	e := d.m.e
	e.view.color = true
	e.view.tint = &tintCache{}
	model := newTrackerModel(context.Background(), e)
	if model.panelTheme.bg == "" {
		t.Fatal("panel background did not come from the terminal")
	}
	model.previewRenderer()
	model.previewRenderer()
	e.tracker = workfile.TrackerSettings{}
	newTrackerModel(context.Background(), e)
	if calls != 1 {
		t.Fatalf("asked terminal %d times", calls)
	}
}

func TestTicketPreviewHiddenCommentsHaveNoHeadingRequests(t *testing.T) {
	p := ticketPreview{t: newTheme(false, ""), width: 60, showComments: false}
	detail := previewDetail()
	detail.Comments[0].Body = []workfile.Block{{Kind: workfile.BlockHeading, Level: 1, Spans: []workfile.Span{{Text: "Hidden heading"}}}}
	if requests := p.headingRequests(detail); len(requests) != 0 {
		t.Fatal("hidden comments requested image work")
	}
	rendered := p.sections(p.ticketBody(&ticketRead{detail: &detail}), 60)
	if strings.Contains(rendered, "Alice") || strings.Contains(rendered, "Comments") {
		t.Fatal("hidden comments were drawn")
	}
}
