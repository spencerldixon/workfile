package cli

import (
	"context"
	"errors"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"workfile/internal/board"
	"workfile/internal/workfile"
)

// trackerReads owns cached ticket reads and the delay before reading a newly
// selected ticket. A result is current only while its read is still cached.
type trackerReads struct {
	byKey      map[string]*ticketRead
	batch      *ticketPolicyBatch
	generation int
	pause      time.Duration
}

type ticketPolicyBatch struct {
	cancel context.CancelFunc
}

type ticketRead struct {
	detail                       *workfile.Detail
	detailErr                    error
	policy                       *workfile.Assessment
	policyErr                    error
	cancel                       context.CancelFunc
	ctx                          context.Context
	detailStarted, policyStarted bool
	checkedAt                    time.Time
	// failed holds the failing jobs of this ticket's PRs, by record ID. It is
	// read only when the ticket is opened, never for board cards.
	failed        map[string][]workfile.FailedCheck
	failedStarted bool
}

func (r *ticketRead) detailDone() bool { return r.detail != nil || r.detailErr != nil }
func (r *ticketRead) policyDone() bool { return r.policy != nil || r.policyErr != nil }
func (r *ticketRead) pending() bool {
	return r.detailStarted && !r.detailDone() || r.policyStarted && !r.policyDone() || r.failedStarted && r.failed == nil
}

type (
	// ticketSettledMsg says the selection stayed put long enough to read.
	ticketSettledMsg struct {
		gen int
		key string
	}
	ticketDetailMsg struct {
		read   *ticketRead
		detail workfile.Detail
		err    error
	}
	ticketPolicyMsg struct {
		read   *ticketRead
		policy workfile.Assessment
		err    error
	}
	ticketPolicyBatchMsg struct {
		batch   *ticketPolicyBatch
		results []ticketPolicyMsg
	}
)

func (t *trackerReads) key(read *ticketRead) string {
	for key, candidate := range t.byKey {
		if candidate == read {
			return key
		}
	}
	return ""
}

func (t *trackerReads) contains(read *ticketRead) bool { return t.key(read) != "" }

func (t *trackerReads) ensure(parent context.Context, ticket string) *ticketRead {
	r := t.byKey[ticket]
	if r == nil {
		ctx, cancel := context.WithCancel(parent)
		r = &ticketRead{ctx: ctx, cancel: cancel}
		t.byKey[ticket] = r
	}
	return r
}

func (r *ticketRead) checkPolicy(e env, ticket string) tea.Cmd {
	r.policyStarted = true
	ctx := r.ctx
	return func() tea.Msg {
		policy, err := readPolicy(ctx, e, ticket)
		return ticketPolicyMsg{r, policy, err}
	}
}

func (t *trackerReads) checkPolicies(parent context.Context, e env, keys []string) tea.Cmd {
	reads := make([]*ticketRead, len(keys))
	for i, key := range keys {
		reads[i] = t.ensure(parent, key)
		reads[i].policyStarted = true
	}
	ctx, cancel := context.WithCancel(parent)
	batch := &ticketPolicyBatch{cancel: cancel}
	t.batch = batch
	return func() tea.Msg {
		defer cancel()
		checks := readPolicies(ctx, e, keys)
		results := make([]ticketPolicyMsg, len(keys))
		for i, check := range checks {
			results[i] = ticketPolicyMsg{reads[i], check.assessment, check.err}
		}
		return ticketPolicyBatchMsg{batch, results}
	}
}

func (t *trackerReads) selectionChanged(previous string, keepPending bool) {
	if r := t.byKey[previous]; r != nil && r.pending() && !keepPending {
		t.discard(previous)
	}
	t.generation++
}

func (t *trackerReads) settle(ticket string) tea.Cmd {
	gen := t.generation
	return tea.Tick(t.pause, func(time.Time) tea.Msg { return ticketSettledMsg{gen, ticket} })
}

func (t *trackerReads) discard(ticket string) {
	if r := t.byKey[ticket]; r != nil && r.cancel != nil {
		r.cancel()
	}
	delete(t.byKey, ticket)
}

func (t *trackerReads) cancelAll() {
	if t.batch != nil {
		t.batch.cancel()
		t.batch = nil
	}
	for _, r := range t.byKey {
		if r.cancel != nil {
			r.cancel()
		}
	}
}

func (t *trackerReads) invalidatePolicy(parent context.Context) {
	// Completed rich previews remain cached, but stale policy evidence does not
	// keep looking fresh after a sync. New checks use the existing bounded queue.
	t.cancelAll()
	for ticket, r := range t.byKey {
		if !r.detailDone() {
			delete(t.byKey, ticket)
			continue
		}
		ctx, cancel := context.WithCancel(parent)
		t.byKey[ticket] = &ticketRead{detail: r.detail, detailErr: r.detailErr, detailStarted: true, ctx: ctx, cancel: cancel}
	}
}

func (t *trackerReads) start(parent context.Context, e env, ticket string) []tea.Cmd {
	r := t.ensure(parent, ticket)
	var cmds []tea.Cmd
	if !r.detailStarted {
		r.detailStarted = true
		ctx := r.ctx
		cmds = append(cmds, func() tea.Msg {
			detail, err := e.client.Detail(ctx, ticket)
			return ticketDetailMsg{r, detail, err}
		})
	}
	if !r.policyStarted && !r.policyDone() {
		cmds = append(cmds, r.checkPolicy(e, ticket))
	}
	return cmds
}

func (t *trackerReads) receivedDetail(msg ticketDetailMsg) bool {
	if !t.contains(msg.read) {
		return false
	}
	msg.read.detailErr = msg.err
	if msg.err == nil {
		msg.read.detail = &msg.detail
	} else {
		msg.read.detail = nil
	}
	return true
}

func (t *trackerReads) receivedPolicy(msg ticketPolicyMsg, now time.Time) string {
	key := t.key(msg.read)
	if key == "" {
		return ""
	}
	msg.read.policyErr, msg.read.checkedAt = msg.err, now
	if msg.err == nil {
		msg.read.policy = &msg.policy
	} else {
		msg.read.policy = nil
	}
	return key
}

// readPolicy checks one ticket as `wf status TICKET` does.
func readPolicy(ctx context.Context, e env, ticket string) (workfile.Assessment, error) {
	check := readPolicies(ctx, e, []string{ticket})[0]
	return check.assessment, check.err
}

type policyCheck struct {
	assessment workfile.Assessment
	err        error
}

type trackerSampleCheck struct {
	ticket workfile.Listing
	policyCheck
}

func checkTrackerSample(ctx context.Context, e env, tickets []workfile.Listing) []trackerSampleCheck {
	var sample []trackerSampleCheck
	for _, ticket := range tickets {
		if e.w.Policy.Transitions[ticket.State].End {
			continue
		}
		sample = append(sample, trackerSampleCheck{ticket: ticket})
		if len(sample) == trackerCheckBatch {
			break
		}
	}
	for group := range slices.Chunk(sample, trackerPolicyBatchSize) {
		keys := make([]string, len(group))
		for i, check := range group {
			keys[i] = check.ticket.Key
		}
		for i, check := range readPolicies(ctx, e, keys) {
			group[i].policyCheck = check
		}
	}
	return sample
}

// readPolicies returns one check per input key, in the order requested.
func readPolicies(ctx context.Context, e env, keys []string) []policyCheck {
	read, err := board.Read(ctx, e.w, e.client, board.Query{Keys: keys})
	checks := make([]policyCheck, len(keys))
	if err != nil {
		for i, key := range keys {
			checks[i].err = err
			// A provider error for one ticket must not hide the others.
			if len(keys) > 1 && ctx.Err() == nil {
				checks[i].assessment, checks[i].err = readPolicy(ctx, e, key)
			}
		}
		return checks
	}
	byKey := make(map[string]workfile.Assessment, len(read.Assessments))
	for _, assessment := range read.Assessments {
		byKey[assessment.Ticket.Key] = assessment
	}
	for i, key := range keys {
		if assessment, ok := byKey[key]; ok {
			checks[i].assessment = assessment
		} else {
			checks[i].err = errors.New(key + " is not visible to your account")
		}
	}
	return checks
}
