package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"workfile/internal/workfile"
)

type boardWaitIdentity struct {
	stage, target, url, fact, text, head, reviewers string
}

type boardWait struct {
	identity boardWaitIdentity
	since    time.Time
}

// primaryBoardAction matches the summary Workfile selected for the card.
func primaryBoardAction(result workfile.NextActions) workfile.WorkAction {
	for _, action := range result.Actions {
		if action.State == result.State && action.Text == result.Summary {
			return action
		}
	}
	return workfile.WorkAction{}
}

func (m *trackerModel) observeBoardWait(ticket string, read *ticketRead) {
	if m.boardWaits == nil || m.whoLoading {
		return
	}
	result := m.nextActions(ticket)
	if result.State != workfile.Waiting {
		delete(m.boardWaits, ticket)
		return
	}
	action := primaryBoardAction(result)
	current := read.policy.Ticket
	id := boardWaitIdentity{stage: current.State, target: action.Target, url: action.URL, fact: action.Fact, text: action.Text}
	for _, connection := range workfile.SortedKeys(current.Records) {
		for _, record := range current.Records[connection] {
			if record.ID != action.Target || record.URL != action.URL {
				continue
			}
			id.head = record.Head
			if action.Fact != "checks" {
				reviewers, _ := record.Facts["review_requests"].([]string)
				names := slices.Clone(reviewers)
				slices.Sort(names)
				id.reviewers = strings.Join(names, "\x00")
			}
		}
	}
	if previous, ok := m.boardWaits[ticket]; !ok || previous.identity != id {
		m.boardWaits[ticket] = boardWait{identity: id, since: read.checkedAt}
	}
}

func (m *trackerModel) boardWaitAge(ticket string, read *ticketRead) string {
	wait, known := m.boardWaits[ticket]
	if !known || wait.since.IsZero() || read == nil || read.checkedAt.IsZero() {
		return ""
	}
	// Use the latest confirmed observation, so a failed refresh cannot make
	// the duration grow. The actual wait may have started before Tracker ran.
	elapsed := read.checkedAt.Sub(wait.since)
	switch {
	case elapsed >= 24*time.Hour:
		return fmt.Sprintf("≥%dd waiting", elapsed/(24*time.Hour))
	case elapsed >= time.Hour:
		return fmt.Sprintf("≥%dh waiting", elapsed/time.Hour)
	case elapsed >= time.Minute:
		return fmt.Sprintf("≥%dm waiting", elapsed/time.Minute)
	default:
		return ""
	}
}
