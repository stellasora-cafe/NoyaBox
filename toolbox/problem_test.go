// SPDX-License-Identifier: MIT
package toolbox

import (
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"net/url"
	"strings"
	"testing"
)

func TestIssueLinkBoundary(t *testing.T) {
	s := d.Snapshot{Directory: "CANARY", Release: "v2.3.4", Event: d.Event{Kind: d.Account, Region: "CANARY", Op: "CANARY", Retries: "CANARY"}}
	s.Identify()
	if s.Event.IssueID != "" {
		t.Fatal("client minted an ID")
	}
	s.Event.IssueID = strings.Repeat("c", 32)
	link := issueURL(s.Event, "CANARY")
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.Path != "/stellasora-cafe/NoyaBox/issues/new" || u.Fragment != "" || len(u.Query()) != 2 {
		t.Fatal("unexpected destination")
	}
	b := u.Query().Get("body")
	for _, wanted := range []string{s.Event.IssueID, "v2.3.4", "identity_mismatch", "公开", "请勿"} {
		if !strings.Contains(b, wanted) {
			t.Fatal(wanted)
		}
	}
	if strings.Contains(link, "CANARY") || strings.Contains(b, "UID") || strings.Contains(b, "token") {
		t.Fatal("unapproved data")
	}
	s.Event.IssueRelease = ""
	if strings.Contains(issueURL(s.Event, "v1.2.3&token=CANARY"), "CANARY") {
		t.Fatal("version injection")
	}
	s.Event.IssueID += "?CANARY"
	if issueURL(s.Event, "v1.2.3") != "" {
		t.Fatal("invalid ID")
	}
}
