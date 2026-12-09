package cli

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"workfile/internal/workfile"
)

func exampleWorkfilePane(width int) workfilePane {
	policy := workfile.Policy{States: []string{"doing", "review", "qa", "released"}, Transitions: map[string]workfile.Transition{
		"doing": {To: []string{"review"}}, "review": {To: []string{"qa", "doing"}}, "qa": {To: []string{"released"}}, "released": {End: true},
	}}
	assessment := &workfile.Assessment{Ticket: workfile.Ticket{Key: "APP-7", State: "review", Records: map[string][]workfile.Record{"host": {
		{ID: "example/api#42", URL: "https://example.com/api/pull/42", Facts: workfile.Facts{"state": "open", "checks": "failure"}},
		{ID: "example/web#7", URL: "https://example.com/web/pull/7", Facts: workfile.Facts{"state": "open", "review_requests": []string{"Alice"}}},
		{ID: "example/worker#9", URL: "https://example.com/worker/pull/9"},
		{ID: "example/docs#3", URL: "https://example.com/docs/pull/3", Facts: workfile.Facts{"state": "merged"}},
	}}}, Routes: []workfile.RouteAssessment{{To: "qa", Checks: []workfile.Check{{Outcome: "fail"}}}, {To: "doing", Backward: true}}}
	actions := workfile.NextActions{State: workfile.NeedsMe, Summary: "Fix failing checks", Actions: []workfile.WorkAction{
		{State: workfile.NeedsMe, Target: "example/api#42", URL: "https://example.com/api/pull/42", Text: "Fix failing checks", Destinations: []string{"qa", "released"}},
		{State: workfile.Waiting, Target: "example/api#42", URL: "https://example.com/api/pull/42", Text: "Wait for approval"},
		{State: workfile.NeedsMe, Target: "APP-7", Text: "Add acceptance criteria", Destinations: []string{"qa"}},
		{State: workfile.Waiting, Target: "example/web#7", URL: "https://example.com/web/pull/7", Text: "Waiting for approval"},
		{State: workfile.AttentionUnknown, Target: "example/worker#9", URL: "https://example.com/worker/pull/9", Text: "Check results unavailable"},
	}}
	return workfilePane{policy: policy, assessment: assessment, actions: actions, width: width, t: newTheme(false, "")}
}

func paneText(p workfilePane) string {
	sections := p.sections()
	var text []string
	for _, section := range sections {
		text = append(text, strings.Join(section, "\n"))
	}
	return strings.Join(text, "\n\n")
}

func TestWorkfilePaneGroupsActionsByTicketAndPR(t *testing.T) {
	p := exampleWorkfilePane(60)
	before := make([]workfile.WorkAction, len(p.actions.Actions))
	copy(before, p.actions.Actions)
	for i := range before {
		before[i].Destinations = slices.Clone(before[i].Destinations)
	}
	text := paneText(p)
	order := []string{"Ticket actions (1)", "APP-7", "1. Add acceptance criteria", "Pull requests (1)", "api#42", "2. Fix failing checks", "worker#9", "web#7", "docs#3", "Workflow", "[Review]"}
	last := -1
	for _, heading := range order {
		at := strings.Index(text, heading)
		if at < 0 || at <= last {
			t.Fatalf("wrong section order for %q:\n%s", heading, text)
		}
		last = at
	}
	for _, target := range []string{"APP-7", "api#42", "web#7", "worker#9", "docs#3"} {
		if strings.Count(text, target) != 1 {
			t.Fatalf("target %s should be named once:\n%s", target, text)
		}
	}
	for _, want := range []string{"Action needed", "unblocks → Qa", "unblocks → Qa · → Released", "Wait for approval", "Waiting for Alice to review", "CI failed", "Review pending", "Merged"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "No action needed") {
		t.Fatalf("PR with no actions should omit the action line:\n%s", text)
	}
	if strings.Count(text, "Fix failing checks") != 1 {
		t.Fatal("same fix repeated across gates or destinations")
	}
	if !reflect.DeepEqual(before, p.actions.Actions) {
		t.Fatal("rendering mutated assessment action data")
	}
}

func TestWorkfilePaneCountsFixesOnTicketAndCountsPRsOnce(t *testing.T) {
	p := exampleWorkfilePane(60)
	p.actions.Actions = append(p.actions.Actions,
		workfile.WorkAction{State: workfile.NeedsMe, Target: "APP-7", Text: "Add a label"},
		workfile.WorkAction{State: workfile.NeedsMe, Target: "example/api#42", Text: "Resolve open review threads"},
	)
	p.t = newTheme(true, "")
	text := paneText(p)
	for _, heading := range []string{p.t.bold("Ticket actions") + " " + p.t.bad("(2)"), p.t.bold("Pull requests") + " " + p.t.bad("(1)")} {
		if !strings.Contains(text, heading) {
			t.Fatalf("missing heading %q:\n%s", heading, text)
		}
	}
	for i := range p.actions.Actions {
		p.actions.Actions[i].State = workfile.Waiting
	}
	p.actions.State = workfile.Waiting
	text = ansi.Strip(paneText(p))
	for _, heading := range []string{"Ticket actions", "Pull requests"} {
		if !strings.Contains(text, heading+"\n") {
			t.Fatalf("expected %q without a count:\n%s", heading, text)
		}
	}
}

func TestWorkfilePaneKeepsDistinctRequiredReviewGroups(t *testing.T) {
	p := exampleWorkfilePane(60)
	p.actions = workfile.NextActions{State: workfile.Waiting, Summary: "Waiting for approval", Actions: []workfile.WorkAction{
		{State: workfile.Waiting, Target: "example/api#42", Text: "Waiting for the required approval", Destinations: []string{"qa"}},
		{State: workfile.Waiting, Target: "example/api#42", Text: "Waiting for the required approval", Destinations: []string{"qa"}},
	}}
	text := paneText(p)
	if strings.Count(text, "Waiting for the required approval") != 2 || strings.Count(text, "api#42") != 1 {
		t.Fatal("display grouping collapsed distinct domain actions or repeated the PR")
	}
}

func TestWorkfilePaneShowsPassingTicketAndPullRequests(t *testing.T) {
	p := exampleWorkfilePane(60)
	p.actions = workfile.NextActions{State: workfile.ReadyToMove, Summary: "Move to qa"}
	text := paneText(p)
	for _, want := range []string{"Ticket actions\n", "APP-7", "No action needed", "Pull requests\n", "docs#3", "Merged"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
	p.assessment.Ticket.Records = nil
	if text := paneText(p); !strings.Contains(text, "Pull requests\nNo linked pull requests") {
		t.Fatalf("missing empty pull requests section:\n%s", text)
	}
}

func TestWorkfilePaneStatesAreHonestAndUnmetOnly(t *testing.T) {
	for _, tc := range []struct {
		state         workfile.AttentionState
		summary, want string
	}{
		{workfile.Waiting, "Waiting for approval", "… Waiting for approval"},
		{workfile.ReadyToMove, "Move to qa", "✓ Move to Qa"},
		{workfile.AttentionUnknown, "Unavailable", "! Cannot establish next action"},
		{workfile.AttentionDone, "Done", "· Done. No next action."},
	} {
		p := exampleWorkfilePane(60)
		p.actions = workfile.NextActions{State: tc.state, Summary: tc.summary}
		if tc.state == workfile.Waiting {
			p.actions.Actions = []workfile.WorkAction{{State: tc.state, Target: "example/web#7", Text: tc.summary}}
		}
		text := paneText(p)
		if !strings.Contains(text, tc.want) {
			t.Fatalf("state %s missing %q:\n%s", tc.state, tc.want, text)
		}
		if strings.Contains(text, "Pull requests (") {
			t.Fatal("no unmet personal actions should mean no PR attention count")
		}
	}
	p := exampleWorkfilePane(60)
	p.assessment.Routes = []workfile.RouteAssessment{{To: "qa"}}
	text := paneText(p)
	if strings.Contains(text, "Policy allows") || !strings.Contains(text, "Can move on") || !strings.Contains(text, "Fix failing checks") {
		t.Fatalf("expected workflow readiness and unresolved fixes in their own sections:\n%s", text)
	}
}

func TestWorkfilePaneFitsPlainAndColourAtNarrowWidths(t *testing.T) {
	for _, color := range []bool{false, true} {
		for _, terminal := range []int{40, 60} {
			p := exampleWorkfilePane(terminal - 4)
			p.t, p.panelTheme, p.v.color = newTheme(color, ""), newTheme(color, "48;5;236"), color
			const injectedColour = "\x1b[35m"
			p.actions.Actions[0].Text = strings.Repeat("界fix ", 20) + injectedColour
			p.policy.States[0] = strings.Repeat("very_long_", 6)
			sections := p.sections()
			renderer := ticketPreview{t: p.t, width: terminal}
			text := renderer.sections(panelBlocks(sections), terminal)
			for _, line := range strings.Split(text, "\n") {
				if ansi.StringWidth(line) > terminal {
					t.Fatalf("%d-column pane overflowed: %q", terminal, line)
				}
			}
			if color {
				for target, edge := range map[string]string{
					"APP-7": p.t.bad("▎"), "api#42": p.t.bad("▎"), "worker#9": p.t.dim("▎"),
					"web#7": p.t.warn("▎"), "docs#3": p.t.good("▎"),
				} {
					edge, _, _ = strings.Cut(edge, "▎")
					if !slices.ContainsFunc(strings.Split(text, "\n"), func(line string) bool {
						return strings.Contains(ansi.Strip(line), target) && strings.Contains(line, "\x1b[48;5;236m"+edge+"▎")
					}) {
						t.Fatalf("missing shaded card with a status edge for %s:\n%s", target, text)
					}
				}
			}
			if !color && strings.Contains(text, "\x1b") {
				t.Fatal("NO_COLOR pane contains escapes")
			}
			if strings.Contains(text, injectedColour) {
				t.Fatal("provider text injected terminal colour")
			}
		}
	}
}

func TestWorkfilePaneLoadingErrorsAndUnknownOwnersNeverLookReady(t *testing.T) {
	for _, mode := range []string{"pending", "error", "owners"} {
		p := exampleWorkfilePane(40)
		switch mode {
		case "pending":
			p.pending = true
			p.assessment = nil
		case "error":
			p.err = errors.New("provider returned HTTP 503")
			p.assessment = nil
		case "owners":
			p.ownersPending = true
		}
		text := paneText(p)
		if strings.Contains(text, "Ready to move") || strings.Contains(text, "Pull requests (") || strings.Contains(text, "Ticket actions (") {
			t.Fatalf("%s falsely assigned readiness or actions", mode)
		}
		if strings.Contains(text, "Where it is") || !strings.Contains(text, "Next action") {
			t.Fatal("pane lost stable headings")
		}
	}
}

func TestTrackerWorkfileChecklistClearsOnlyFromNewEvidence(t *testing.T) {
	f := inboxSource(1)
	d := driveWithSettings(t, f, 160, 50, graphics{}, options{}, boardSettings())
	enableInbox(d)
	if !strings.Contains(d.pane(), "Pull requests (1)") || !strings.Contains(d.pane(), "Fix failing checks") {
		t.Fatal("missing actionable checklist")
	}
	d.press("enter", "e") // Inbox dismissal must not hide a ticket requirement.
	if !strings.Contains(d.pane(), "Fix failing checks") {
		t.Fatal("unmet requirement was dismissible locally")
	}
	record := f.records["APP-1"]["github"][0]
	record.Facts = maps.Clone(record.Facts)
	record.Facts["checks"] = "success"
	f.records["APP-1"] = map[string][]workfile.Record{"github": {record}}
	d.press("r")
	if strings.Contains(d.pane(), "Fix failing checks") || strings.Contains(d.pane(), "Pull requests (") {
		t.Fatalf("resolved requirement remained after refresh:\n%s", d.pane())
	}
}

func TestTrackerWorkfileChecklistScrollsPastShortTicketDescription(t *testing.T) {
	f := inboxSource(1)
	record := f.records["APP-1"]["github"][0]
	var records []workfile.Record
	for i := 1; i <= 18; i++ {
		r := record
		r.ID = fmt.Sprintf("example/app#%d", i)
		r.URL = fmt.Sprintf("https://example.com/pr/%d", i)
		records = append(records, r)
	}
	f.records["APP-1"] = map[string][]workfile.Record{"github": records}
	for _, view := range []string{"flow", "tickets"} {
		for _, input := range []string{"wheel", "keyboard"} {
			t.Run(view+"/"+input, func(t *testing.T) {
				d := driveWithSettings(t, f, 160, 40, graphics{}, options{view: view}, boardSettings())
				enableInbox(d)
				left, _ := d.m.columns()
				wheel := tea.MouseWheelMsg{X: left + 2, Y: 20, Button: tea.MouseWheelDown}
				if view == "tickets" && input == "wheel" {
					d.send(wheel)
					if d.m.side.AtTop() || !d.m.pane.AtTop() {
						t.Fatal("scrolling the preview must move only the pane under the pointer")
					}
				}
				d.press("enter")
				if d.m.View().MouseMode == tea.MouseModeNone {
					t.Fatal("reader must request wheel events from the terminal")
				}
				d.refuses("Workflow")
				for range d.m.side.TotalLineCount() {
					if d.m.side.AtBottom() {
						break
					}
					if input == "wheel" {
						d.send(wheel)
					} else {
						d.press("f")
					}
				}
				if !d.m.side.AtBottom() {
					t.Fatalf("%s did not reach the end of the PR list", input)
				}
				d.wants("Workflow")
				d.refuses("Checked at")
				before := d.m.side.YOffset()
				d.send(tea.WindowSizeMsg{Width: 160, Height: 40})
				if d.m.side.YOffset() != before {
					t.Fatal("redrawing reset the checklist scroll position")
				}
			})
		}
	}
}
