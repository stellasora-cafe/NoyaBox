// SPDX-License-Identifier: MIT
package diagnostics

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// The first 128 bits are the existing public report ID. Only the client
// creating the failure can supply the independent random preimage at grant
// time. It never enters the event log, public URL, or either ZIP.
func reference(nonce string) string {
	digest := sha256.Sum256([]byte("NoyaBox/issue/v1/" + nonce))
	return hex.EncodeToString(digest[:16])
}

func ValidReference(id string) bool { return reportID.MatchString(id) }

func (s *Snapshot) Identify() {
	if s.Event.IssueID != "" {
		return
	}
	var seed [32]byte
	rand.Read(seed[:])
	s.nonce = hex.EncodeToString(seed[:])
	s.Event.IssueID = reference(s.nonce)
	if releaseRE.MatchString(s.Release) {
		s.Event.IssueRelease = s.Release
	}
}
