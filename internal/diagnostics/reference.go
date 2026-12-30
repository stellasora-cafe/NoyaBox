// SPDX-License-Identifier: MIT
package diagnostics

import (
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"regexp"
)

func ValidReference(id string) bool { return reportID.MatchString(id) }

var localRef = regexp.MustCompile("^[0-9a-f]{16}$")

// Associate the queue with local history. This is never a report ID.
func (s *Snapshot) Identify() {
	if s.Event.Local != "" || s.Event.IssueID != "" {
		return
	}
	if s.Event.Record != nil {
		s.Event.Local = s.Event.Record.ID
	} else {
		s.Event.Local = evidence.ID()
	}
	if releaseRE.MatchString(s.Release) {
		s.Event.IssueRelease = s.Release
	}
}
func (m *Manager) Delivery(e Event) Item {
	_, _, _, items := m.Status()
	for _, item := range items {
		if e.Local != "" && item.Local == e.Local || e.IssueID != "" && item.ID == e.IssueID {
			return item
		}
	}
	return Item{}
}
