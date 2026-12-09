package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"
	"workfile/internal/workfile"
)

type fakeSource struct {
	mu           sync.Mutex
	tickets      []workfile.Ticket
	limit        int
	keys, tested []string
	testErrors   map[string]error
	// wf tickets
	listing        []workfile.Listing
	listingReads   int
	listingErr     error
	scope          string
	identityErr    error
	identities     int
	details        map[string]workfile.Detail
	detailErr      error
	policyErr      error
	detailReads    []string
	policyReads    []string
	policyBatches  [][]string
	recordBatches  [][]string
	branchSearches []bool
	records        map[string]map[string][]workfile.Record
	images         map[string][]byte
	imageReads     []string
	// Tracker inbox
	activity        []workfile.Activity
	activityErr     error
	activityQueries []workfile.ActivityQuery
	activitySince   []time.Time
	updated         map[string]time.Time
	myPRs           map[string][]workfile.Record
	myPRsErr        error
	myPRsReads      int
	// failing jobs, by record ID
	failedChecks     map[string][]workfile.FailedCheck
	failedCheckReads []string
}

func (f *fakeSource) FailedChecks(_ context.Context, connection string, record workfile.Record) ([]workfile.FailedCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failedCheckReads = append(f.failedCheckReads, connection+"/"+record.ID)
	return f.failedChecks[record.ID], nil
}

func (f *fakeSource) Activity(_ context.Context, q workfile.ActivityQuery, since time.Time) (workfile.ActivityResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activityQueries = append(f.activityQueries, q)
	f.activitySince = append(f.activitySince, since)
	return workfile.ActivityResult{Events: f.activity, Updated: f.updated}, f.activityErr
}
func (f *fakeSource) InboxPRs(context.Context, workfile.InboxSettings) (map[string][]workfile.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.myPRsReads++
	return f.myPRs, f.myPRsErr
}

func (f *fakeSource) Listing(_ context.Context, scope string) ([]workfile.Listing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listingReads++
	f.scope = scope
	return f.listing, f.listingErr
}
func (f *fakeSource) Detail(_ context.Context, key string) (workfile.Detail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detailReads = append(f.detailReads, key)
	return f.details[key], f.detailErr
}
func (f *fakeSource) Image(_ context.Context, attachment string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imageReads = append(f.imageReads, attachment)
	if data, ok := f.images[attachment]; ok {
		return data, nil
	}
	return nil, errors.New("no such image")
}

func (f *fakeSource) Tickets(_ context.Context, keys []string, limit int) ([]workfile.Ticket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.limit = limit
	f.keys = keys
	f.policyReads = append(f.policyReads, keys...)
	f.policyBatches = append(f.policyBatches, slices.Clone(keys))
	if f.policyErr != nil {
		return nil, f.policyErr
	}
	result := slices.Clone(f.tickets)
	if len(keys) > 0 {
		result = slices.DeleteFunc(result, func(t workfile.Ticket) bool { return !slices.Contains(keys, t.Key) })
	}
	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}
func (f *fakeSource) Records(_ context.Context, tickets []workfile.Ticket, searchBranches bool) ([]workfile.Ticket, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := slices.Clone(tickets)
	keys := make([]string, len(result))
	for i := range result {
		keys[i] = result[i].Key
		if records, ok := f.records[result[i].Key]; ok {
			result[i].Records = records
		}
	}
	f.recordBatches = append(f.recordBatches, keys)
	f.branchSearches = append(f.branchSearches, searchBranches)
	return result, nil, nil
}
func (f *fakeSource) Identity(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.identities++
	return "example-bob", f.identityErr
}
func (f *fakeSource) Test(_ context.Context, name string) (string, error) {
	f.tested = append(f.tested, name)
	return "connected", f.testErrors[name]
}

func fixtureTicket(key, state, description string) workfile.Ticket {
	return workfile.Ticket{Key: key, Title: "A clear account settings page", State: state, Summary: "In progress · assigned to Bob", URL: "https://example-team.atlassian.net/browse/" + key,
		Facts: workfile.Facts{"description": description, "type": "Bug", "labels": []workfile.Actor{}, "headings": []string{}},
	}
}

func invoke(t *testing.T, f *fakeSource, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if !slices.Contains(args, "--dir") {
		args = append(args, "--dir", "../../example")
	}
	code := run(context.Background(), args, &out, &errOut, "test", func(*workfile.Workspace) source { return f })
	return code, out.String(), errOut.String()
}

func TestOnlyThreeCommandsAndInvalidOptions(t *testing.T) {
	for _, args := range [][]string{{"validate"}, {"providers"}, {"status", "--why"}, {"status", "--limit", "0"}, {"status", "--me", "--user", "bob"}, {"setup", "--all"}, {"status", "../secret"}} {
		code, _, err := invoke(t, &fakeSource{}, args...)
		if code != 2 || err == "" {
			t.Fatalf("%v: %d %q", args, code, err)
		}
	}
	for _, args := range [][]string{nil, {"--help"}, {"status", "--help"}, {"--version"}} {
		var out bytes.Buffer
		if code := Run(context.Background(), args, &out, io.Discard, "v1.2.3"); code != 0 {
			t.Fatal(code)
		}
		if out.Len() == 0 {
			t.Fatal("empty help/version")
		}
	}
}

func TestStatusIncludesCompletedTicketsAndHealthOnlyViolations(t *testing.T) {
	f := &fakeSource{tickets: []workfile.Ticket{fixtureTicket("APP-1", "todo", "short"), fixtureTicket("APP-2", "done", "short")}}
	for i := range f.tickets {
		f.tickets[i].Assignee = "example-bob-account-id"
	}
	code, out, _ := invoke(t, f, "status", "--user", "bob")
	if code != 1 || !strings.Contains(out, "APP-1") || !strings.Contains(out, "APP-2") || !strings.Contains(out, "Needs work") || !strings.Contains(out, "Out of policy") {
		t.Fatalf("%d\n%s", code, out)
	}
	code, out, _ = invoke(t, f, "status", "--stage", "done")
	if code != 1 || strings.Contains(out, "APP-1") || !strings.Contains(out, "APP-2") {
		t.Fatalf("%d\n%s", code, out)
	}
	f.tickets = f.tickets[:1]
	// A ticket that is only blocked still exits 1: status counts blocked work.
	code, out, _ = invoke(t, f, "status")
	if code != 1 || !strings.Contains(out, "in policy") || strings.Contains(out, "Gates") {
		t.Fatalf("%d\n%s", code, out)
	}
}

func TestHealthSummaryIsInPipelineOrderWithPercentages(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	f := &fakeSource{tickets: []workfile.Ticket{
		fixtureTicket("APP-1", "todo", "short"), fixtureTicket("APP-2", "done", "short"),
		fixtureTicket("APP-3", "done", strings.Repeat("x", 120)), fixtureTicket("APP-4", "todo", strings.Repeat("x", 120)),
	}}
	for i := range 30 {
		f.tickets = append(f.tickets, fixtureTicket(fmt.Sprintf("APP-%d", i+10), "todo", strings.Repeat("x", 120)))
	}
	code, out, _ := invoke(t, f, "status")
	if code != 1 || f.limit != 0 {
		t.Fatalf("code %d, fetch limit %d (health checks everything by default)\n%s", code, f.limit, out)
	}
	for _, want := range []string{"2 of 34 tickets are out of policy", "34 tickets", "Gates", "Stages", "Description: at least 100 characters", "%", "wf status --gate"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "APP-2") {
		t.Fatalf("summary should not list tickets\n%s", out)
	}
	stages := out[strings.Index(out, "Stages"):]
	last := -1
	for _, name := range []string{"todo", "doing", "review", "done"} {
		at := strings.Index(stages, name)
		if at < last {
			t.Fatalf("stages out of pipeline order\n%s", out)
		}
		last = at
	}
	_, out, _ = invoke(t, f, "status", "--limit", "5")
	if f.limit != 5 || !strings.Contains(out, "sample") {
		t.Fatalf("an explicit limit must be flagged as a sample (fetch limit %d)\n%s", f.limit, out)
	}
}

func TestHealthDrillDownFilters(t *testing.T) {
	f := &fakeSource{tickets: []workfile.Ticket{fixtureTicket("APP-1", "todo", "short"), fixtureTicket("APP-2", "done", "short")}}
	_, out, _ := invoke(t, f, "status", "--gate", "refinement")
	if !strings.Contains(out, "APP-2") || strings.Contains(out, "APP-1") || strings.Contains(out, "pull request:") {
		t.Fatalf("%s", out)
	}
	_, out, _ = invoke(t, f, "status", "--gate", "code_review", "--stage", "done")
	if strings.Contains(out, "APP-2") {
		t.Fatalf("APP-2 does not fail code_review:\n%s", out)
	}
	for _, args := range [][]string{{"status", "--gate", "nope"}, {"status", "--stage", "nope"}} {
		if code, _, err := invoke(t, f, args...); code != 2 || err == "" {
			t.Fatalf("%v: %d %q", args, code, err)
		}
	}
}

func TestNamedTicketsFiltersAndLimits(t *testing.T) {
	f := &fakeSource{}
	for i := range 30 {
		f.tickets = append(f.tickets, fixtureTicket(fmt.Sprintf("APP-%d", i+1), "todo", strings.Repeat("x", 120)))
	}
	f.tickets[29].Assignee = "example-bob-account-id"
	code, out, err := invoke(t, f, "status", "--user", "bob", "--limit", "1")
	if code != 0 || f.limit != 0 || !strings.Contains(out, "APP-30") || err != "" {
		t.Fatalf("code %d, fetch limit %d: %s %s", code, f.limit, out, err)
	}
	code, out, _ = invoke(t, f, "status", "app-30", "--limit=1")
	if code != 0 || f.limit != 0 || !strings.Contains(out, "Ready to move to doing.") {
		t.Fatalf("%d %s", code, out)
	}
	code, _, err = invoke(t, f, "status", "APP-404")
	if code != 2 || !strings.Contains(err, "not visible") {
		t.Fatalf("%d %q", code, err)
	}
	_, out, _ = invoke(t, f, "status", "--limit", "2")
	if f.limit != 2 || strings.Contains(out, "APP-30") {
		t.Fatalf("fetch limit %d: %s", f.limit, out)
	}
}

func TestMeMatchesPRAuthorsAndRequestedReviewers(t *testing.T) {
	t.Setenv("WORKFILE_CONFIG_FILE", t.TempDir()+"/absent.yml")
	t.Setenv("NO_COLOR", "1")
	for _, role := range []string{"author", "review_requests"} {
		t.Run(role, func(t *testing.T) {
			tk := fixtureTicket("APP-42", "review", strings.Repeat("x", 120))
			facts := workfile.Facts{"checks": "success", "approvals": []workfile.Actor{}, "labels": []string{}, "author": "someone-else", "review_requests": []string{}}
			if role == "author" {
				facts["author"] = "example-bob"
			} else {
				facts["review_requests"] = []string{"example-bob"}
			}
			tk.Records = map[string][]workfile.Record{"github": {{ID: "api#1", People: []string{"example-bob"}, Facts: facts}}}
			f := &fakeSource{tickets: []workfile.Ticket{tk}}
			code, out, _ := invoke(t, f, "status", "--me")
			if code != 1 || !strings.Contains(out, "APP-42") || !strings.Contains(out, "Only tickets involving you.") {
				t.Fatalf("%d %s", code, out)
			}
		})
	}
}

func TestConnectionsContinueAfterFailure(t *testing.T) {
	f := &fakeSource{testErrors: map[string]error{"github": errors.New("token expired")}}
	code, out, _ := invoke(t, f, "setup", "--test")
	if code != 1 || !slices.Equal(f.tested, []string{"github", "jira"}) || !strings.Contains(out, "token expired") || !strings.Contains(out, "✓ jira") {
		t.Fatalf("%d %v %s", code, f.tested, out)
	}
	f.tested = nil
	code, _, _ = invoke(t, f, "setup", "--test", "jira")
	if code != 0 || !slices.Equal(f.tested, []string{"jira"}) {
		t.Fatal("named connection not respected")
	}
}

func TestUnmappedTicketIsAnError(t *testing.T) {
	tk := fixtureTicket("APP-42", "", "")
	tk.Error = "Unmapped Jira status"
	code, out, _ := invoke(t, &fakeSource{tickets: []workfile.Ticket{tk}}, "status")
	if code != 2 || !strings.Contains(out, "1 more could not be checked") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestPlainAndNarrowOutput(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("COLUMNS", "40")
	tk := fixtureTicket("APP-42", "todo", "short")
	tk.Title = "A long 日本語 title with multiple words and an unbrokenlongwordhere"
	_, out, _ := invoke(t, &fakeSource{tickets: []workfile.Ticket{tk}}, "status")
	if strings.Contains(out, "\x1b") {
		t.Fatal("pipe contains terminal escapes")
	}
	for _, line := range strings.Split(out, "\n") {
		if runewidth.StringWidth(line) > 40 {
			t.Fatalf("line too wide: %q", line)
		}
	}
	if strings.Contains(clean("hello\x1b\a\r\u202e"), "\x1b") {
		t.Fatal("control sequence escaped sanitisation")
	}
	var b bytes.Buffer
	v := view{out: &b, color: true, width: 80}
	if strings.Contains(v.link("ticket", "javascript:alert(1)"), "\x1b") {
		t.Fatal("unsafe hyperlink")
	}
	if !strings.Contains(v.link("ticket", "https://example.com"), "\x1b]8") {
		t.Fatal("missing terminal hyperlink")
	}
}

func boardFixture() *fakeSource {
	long := strings.Repeat("x", 120)
	doing := fixtureTicket("APP-57", "doing", long)
	doing.Title, doing.Assignee = "Add a delivery estimate", "example-bob-account-id"
	review := fixtureTicket("APP-42", "review", long)
	review.Title = "Improve account settings"
	review.Records = map[string][]workfile.Record{"github": {{ID: "api#31", Repository: "example-team/api", URL: "https://github.com/example-team/api/pull/31",
		People: []string{"example-bob"}, Facts: workfile.Facts{"checks": "success", "state": "open", "author": "example-alice", "review_requests": []string{"example-bob"}, "approvals": []workfile.Actor{}, "labels": []string{}}}}}
	return &fakeSource{tickets: []workfile.Ticket{fixtureTicket("APP-61", "todo", long), doing, review, fixtureTicket("APP-70", "done", "short")}}
}

// bobsBoardFixture is boardFixture with every ticket assigned to Bob, so his
// own-work screen shows the whole board.
func bobsBoardFixture() *fakeSource {
	f := boardFixture()
	for i := range f.tickets {
		f.tickets[i].Assignee = "example-bob-account-id"
	}
	return f
}

func TestStatusGroupsTicketsByWhatToDo(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	_, out, _ := invoke(t, bobsBoardFixture(), "status", "--user", "bob")
	last := -1
	for _, want := range []string{"1 ticket can move on, 2 need work and 1 is out of policy.", "Ready to move", "APP-61", "Needs work", "Link at least 1 PR", "APP-57", "Out of policy", "APP-70"} {
		at := strings.Index(out, want)
		if at < 0 || at < last {
			t.Fatalf("%q missing or out of order\n%s", want, out)
		}
		last = at
	}
	for _, want := range []string{"todo → doing", "example-team/api #31 · review", "Expand the description to at least 100 characters · refinement"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "include APP-57") {
		t.Fatalf("a shared fix is worded for every ticket, not one\n%s", out)
	}
	_, out, _ = invoke(t, boardFixture(), "status", "--failing")
	if strings.Contains(out, "APP-61") {
		t.Fatalf("--failing must hide ready tickets\n%s", out)
	}
}

func TestStatusForOnePersonListsOnlyTheirWork(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("WORKFILE_CONFIG_FILE", t.TempDir()+"/absent.yml")
	f := boardFixture()
	finished := fixtureTicket("APP-99", "done", strings.Repeat("x", 120))
	finished.Assignee = "example-bob-account-id"
	finished.Records = map[string][]workfile.Record{"github": {{ID: "api#9", Repository: "example-team/api", URL: "https://github.com/example-team/api/pull/9",
		Facts: workfile.Facts{"checks": "success", "state": "merged", "author": "example-alice", "review_requests": []string{}, "approvals": []workfile.Actor{{ID: "example-alice", Value: "example-alice"}}, "labels": []string{"low-risk"}}}}}
	f.tickets = append(f.tickets, finished)
	_, out, _ := invoke(t, f, "status", "--user", "bob")
	for _, want := range []string{"Only tickets involving Bob.", "APP-57", "APP-42", "1 done ticket is not shown."} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"APP-61", "APP-99"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("%q is not Bob's work in progress\n%s", unwanted, out)
		}
	}
}

func TestLanesTintWhenTheTerminalAnswers(t *testing.T) {
	t.Setenv("COLORTERM", "truecolor")
	var out bytes.Buffer
	v := view{out: &out, color: true, width: 80}
	terminalBackground = func() (uint8, uint8, uint8, bool) { return 0, 0, 0, true }
	t.Cleanup(func() { terminalBackground = queryTerminalBackground })
	bg := v.laneBackground()
	if bg != "48;2;18;18;18" {
		t.Fatalf("a black background should tint lighter, got %q", bg)
	}
	v.lane(red, styled("DOING · 1 ticket", "1"), []row{{plain("APP-1  "), styled("✗ gate", red)}}, bg)
	text := out.String()
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if line == "" {
			continue
		}
		if !strings.Contains(line, "\x1b["+bg+"m") || !strings.HasSuffix(line, "\x1b[0m") {
			t.Fatalf("every lane line carries the background: %q", line)
		}
	}
	if !strings.Contains(text, "\x1b[31m▌\x1b[0m\x1b["+bg+"m") || !strings.Contains(text, "\x1b[0m\x1b["+bg+"m  ") {
		t.Fatalf("styled text must restore the background afterwards:\n%q", text)
	}

	terminalBackground = func() (uint8, uint8, uint8, bool) { return 0, 0, 0, false }
	if v.laneBackground() != "" {
		t.Fatal("no answer, no background")
	}
	t.Setenv("WORKFILE_BACKGROUND", "off")
	terminalBackground = func() (uint8, uint8, uint8, bool) { return 0, 0, 0, true }
	if v.laneBackground() != "" {
		t.Fatal("the setting turns the background off")
	}
	if lr, lg, lb := laneTint(255, 255, 255); lr >= 255 || lg >= 255 || lb >= 255 {
		t.Fatal("a white background should tint darker")
	}
	if r, g, b, ok := parseBackground([]byte("\x1b]11;rgb:1e1e/2020/2424\x07")); !ok || r != 30 || g != 32 || b != 36 {
		t.Fatalf("%d %d %d %v", r, g, b, ok)
	}
	if _, _, _, ok := parseBackground([]byte("nonsense")); ok {
		t.Fatal("garbage is not a colour")
	}
}

func TestGateReportShowsRulesAndStages(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	_, out, _ := invoke(t, boardFixture(), "status", "--gate", "refinement")
	for _, want := range []string{"gate refinement", "REFINEMENT", "tickets that must pass this gate fail it", "Description: at least 100 characters", "WHERE THEY ARE", "DONE · 1 ticket"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "pull request:") {
		t.Fatalf("only the named gate's reasons belong here\n%s", out)
	}
	_, out, _ = invoke(t, boardFixture(), "status", "--gate", "code_review")
	if !strings.Contains(out, "✓ All") && !strings.Contains(out, "No ticket has to pass") {
		t.Fatalf("a passing gate says so\n%s", out)
	}
}

func TestBoardsFitNarrowTerminals(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("WORKFILE_CONFIG_FILE", t.TempDir()+"/absent.yml")
	for _, width := range []string{"40", "60"} {
		t.Setenv("COLUMNS", width)
		for _, args := range [][]string{{"status"}, {"status", "--user", "bob"}, {"status", "--gate", "refinement"}, {"status", "--stage", "review"}} {
			_, out, _ := invoke(t, boardFixture(), args...)
			for _, line := range strings.Split(out, "\n") {
				if limit, _ := strconv.Atoi(width); runewidth.StringWidth(line) > limit {
					t.Fatalf("%v at %s columns: line too wide (%d): %q", args, width, runewidth.StringWidth(line), line)
				}
			}
		}
	}
}

func TestStatusWordsFixesLikeTheTicketView(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("WORKFILE_CONFIG_FILE", t.TempDir()+"/absent.yml")
	pr := func(id string, n int) workfile.Record {
		return workfile.Record{ID: id, Repository: "example-team/api", URL: fmt.Sprintf("https://github.com/example-team/api/pull/%d", n), People: []string{"example-bob"},
			Facts: workfile.Facts{"checks": "success", "state": "open", "author": "example-bob", "review_requests": []string{}, "approvals": []workfile.Actor{}, "labels": []string{}}}
	}
	tk := fixtureTicket("APP-57", "done", "short")
	tk.Title, tk.Assignee = "Improve account settings", "example-bob-account-id"
	tk.Records = map[string][]workfile.Record{"github": {pr("api#31", 31), pr("api#18", 18)}}
	_, board, _ := invoke(t, &fakeSource{tickets: []workfile.Ticket{tk}}, "status", "--user", "bob")
	_, single, _ := invoke(t, &fakeSource{tickets: []workfile.Ticket{tk}}, "status", "APP-57")
	for _, fix := range []string{"Expand the description to at least 100 characters", "Get at least 1 approval"} {
		if !strings.Contains(board, fix) || !strings.Contains(single, fix) {
			t.Fatalf("both views should word %q the same\nboard:\n%s\nsingle:\n%s", fix, board, single)
		}
	}
	for _, pr := range []string{"example-team/api #31", "example-team/api #18"} {
		if strings.Count(board, "Get at least 1 approval · "+pr+" · code review") != 1 {
			t.Fatalf("%q needs its own approval, named once\n%s", pr, board)
		}
	}
}

func TestEveryCommandIsInHelpAndTakesItsOwnFlags(t *testing.T) {
	for name, c := range commands {
		if !strings.Contains(helpText("."), "\n  "+name+" ") {
			t.Errorf("%s is not described in help", name)
		}
		if c.run == nil {
			t.Errorf("%s has nothing to run", name)
		}
		if !slices.Contains(c.flags, "dir") {
			t.Errorf("%s does not take --dir", name)
		}
	}
}

func TestParseRejectsAnotherCommandsFlag(t *testing.T) {
	for _, args := range [][]string{{"check", "--gate", "code_review"}, {"setup", "--json"}, {"policy", "--lint", "--me"}} {
		_, err := parse(args)
		if err == nil || !strings.Contains(err.Error(), "is not an option for wf "+args[0]) {
			t.Errorf("%v: %v", args, err)
		}
	}
}
