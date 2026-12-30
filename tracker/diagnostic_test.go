// SPDX-License-Identifier: MIT
package tracker

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

func TestDiagnosticImportSyntax(t *testing.T) {
	s := storageOpen(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "PRIVATE_CANARY.json")
	storageOK(t, os.WriteFile(path, []byte(`{"PRIVATE_CANARY":]`), 0600))
	ctx, tr := evidence.Begin(t.Context(), evidence.Patch{}, nil)
	err := s.transaction(ctx, func(tx *storageTx) error {
		_, err := tx.importFiles([]string{path})
		return err
	})
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatal(err)
	}
	r := tr.Finish("failed", err)
	snap := d.Snapshot{Release: "v0.0.2", Event: d.Event{Kind: d.Other, Record: &r, Advice: "招募记录未能导入", Region: "cn", Op: "sync", Elapsed: d.Unknown}}
	z, err := snap.Manual("", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := z.ZIP()
	if err != nil || bytes.Contains(b, []byte("PRIVATE_CANARY")) || !bytes.Contains(b, []byte("archive_import.go")) || !bytes.Contains(b, []byte("offset")) || !bytes.Contains(b, []byte("parse")) {
		t.Fatal("missing or unsafe evidence", err)
	}
}
