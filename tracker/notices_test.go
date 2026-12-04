package tracker

import (
	"os"
	"strings"
	"testing"
)

func TestThirdPartyNotices(t *testing.T) {
	notices, err := os.ReadFile("../THIRD_PARTY_NOTICES")
	if err != nil {
		t.Fatal(err)
	}
	if ThirdPartyNotices != string(notices) {
		t.Fatal("embedded notices differ from THIRD_PARTY_NOTICES")
	}
	for _, copyright := range []string{
		"Copyright (c) 2026 StellaSoraTracker contributors",
		"Copyright (c) 2024 Hugo Smits",
	} {
		if !strings.Contains(ThirdPartyNotices, copyright) {
			t.Errorf("embedded notices are missing %q", copyright)
		}
	}
}
