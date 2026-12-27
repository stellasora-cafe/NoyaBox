package jploc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdaptiveToolboxLab(t *testing.T) {
	run := os.Getenv("STELLA_TEST_LAB")
	if run == "" {
		t.Skip("isolated fixture required")
	}
	if !filepath.IsLocal(run) || filepath.Base(run) != run {
		t.Fatal(run)
	}
	w := filepath.Join("..", "build", "adaptive-230")
	for _, p := range []Profile{JPProfile(), CNUncensorProfile()} {
		tag := strings.TrimPrefix(p.GameTag, "StellaSora_")
		t.Run(tag, func(t *testing.T) {
			check := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			var f struct {
				Game   string
				Before map[string]string
			}
			raw, e := os.ReadFile(filepath.Join(w, "evidence", run, "fixture-"+tag+".json"))
			check(e)
			check(json.Unmarshal(raw, &f))
			dir, e := filepath.EvalSymlinks(f.Game)
			check(e)
			if !strings.EqualFold(dir, filepath.Join("E:/tmp/ss-cafe-230-20261222/work", run, "星塔旅人 测试 "+tag)) {
				t.Fatal(dir)
			}
			marker, e := os.ReadFile(filepath.Join(dir, p.Executable))
			check(e)
			if string(marker) != "Inert layout marker. This directory contains only data." || len(f.Before) < 100 {
				t.Fatal("unsafe lab")
			}
			verify := func() {
				for name, h := range f.Before {
					b, e := os.ReadFile(filepath.Join(dir, name))
					check(e)
					if fmt.Sprintf("%x", sha256.Sum256(b)) != h {
						t.Fatal(name)
					}
				}
			}
			verify()
			ctx := context.Background()
			m := NewManagerWithProfile(t.TempDir(), p)
			files, e := filepath.Glob(filepath.Join(w, "frozen", "StellaSora_"+tag+"_*.zip"))
			check(e)
			progress := func(string, int, int) {}
			ok, e := m.ImportAdaptive(ctx, files[0], progress)
			check(e)
			if !ok || !m.AdaptiveCached() {
				t.Fatal("import")
			}
			var ids []string
			for _, mod := range p.Modules {
				ids = append(ids, mod.ID)
			}
			probe := m.adaptiveProbe
			if run == "toolboxtrial" {
				snap, e := probe(ctx, dir)
				check(e)
				if !snap.Maintenance {
					t.Fatal("maintenance ended")
				}
				r, e := m.ApplyAdaptive(ctx, dir, ids, progress)
				check(e)
				if r != nil {
					t.Fatal("unexpected install")
				}
				verify()
				snap.Maintenance = false
				probe = func(context.Context, string) (AdaptiveSnapshot, error) { return snap, nil }
			}
			for i, selection := range [][]string{ids, ids, ids[:1], ids} {
				r, e := m.applyAdaptive(ctx, dir, selection, progress, probe)
				check(e)
				if r == nil || i == 1 && r.Changed != 0 || i != 1 && r.Changed == 0 {
					t.Fatalf("stage %d: %+v", i, r == nil)
				}
				t.Log(i, r.Changed, len(r.State.Files))
			}
			_, e = m.Restore(ctx, dir)
			check(e)
			verify()
		})
	}
}
