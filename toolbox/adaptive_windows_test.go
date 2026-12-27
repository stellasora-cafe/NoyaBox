package toolbox

import (
	"context"
	"github.com/stellasora-cafe/noyabox/jploc"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdaptiveBadImport(t *testing.T) {
	dir := t.TempDir()
	m := jploc.NewManagerWithProfile(t.TempDir(), jploc.JPProfile())
	ctx := context.Background()
	progress := func(string, int, int) {}
	if ok, err := m.ImportAdaptive(ctx, dir, progress); ok || err != nil {
		t.Fatal("legacy directory", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "resources.pack"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.ImportAdaptive(ctx, dir, progress); !ok || err == nil || m.AdaptiveCached() {
		t.Fatal("accepted corrupt package")
	}
	for _, a := range []string{locPreload, locAdaptive} {
		if !isLocAction(a) {
			t.Fatal(a)
		}
	}
}

func TestAdaptivePageLab(t *testing.T) {
	run := os.Getenv("STELLA_PAGE_LAB")
	if run == "" {
		t.Skip("isolated fixture required")
	}
	if !filepath.IsLocal(run) || filepath.Base(run) != run {
		t.Fatal(run)
	}
	for _, region := range []launcherRegion{regionJP, regionCN} {
		p := patchMetaFor(region).profile
		tag := strings.TrimPrefix(p.GameTag, "StellaSora_")
		t.Run(tag, func(t *testing.T) {
			dir := filepath.Join("E:/tmp/ss-cafe-230-20261222/work", run, "星塔旅人 测试 "+tag)
			real, e := filepath.EvalSymlinks(dir)
			if e != nil || !strings.EqualFold(dir, real) {
				t.Fatal(dir, e)
			}
			b, e := os.ReadFile(filepath.Join(dir, p.Executable))
			if e != nil || string(b) != "Inert layout marker. This directory contains only data." {
				t.Fatal("unsafe fixture")
			}
			server := httptest.NewServer(http.FileServer(http.Dir(filepath.Join("..", "build", "adaptive-230", "toolbox", "cloud", tag))))
			defer server.Close()
			settings := locSettings{JPLocBaseURL: server.URL}
			if os.Getenv("STELLA_TEST_ONLINE") == "1" {
				settings.JPLocBaseURL = p.DefaultBaseURL
			}
			for _, mod := range p.Modules {
				settings.JPLocEnabledModules = append(settings.JPLocEnabledModules, mod.ID)
			}
			m := newPatchManager(t.TempDir(), region, settings)
			m.BackupDir = t.TempDir()
			ctx := context.Background()
			if !m.AdaptiveOnline(ctx) {
				t.Fatal("HEAD")
			}
			action := func(a string) string {
				msg, e := runLocAction(ctx, m, region, settings, dir, a, "", &downloadRate{}, func(string, int, int) {})
				if e != nil {
					t.Fatal(a, e)
				}
				t.Log(msg)
				return msg
			}
			action(locPreload)
			if !m.AdaptiveCached() {
				t.Fatal("cache")
			}
			server.Close()
			msg := action(locAdaptive)
			if run == "toolboxtrial" {
				if !strings.Contains(msg, "未写入游戏") {
					t.Fatal(msg)
				}
				return
			}
			if !strings.Contains(msg, "已验证") {
				t.Fatal(msg)
			}
			if !strings.Contains(action(locInstall), "写入 0 个") {
				t.Fatal("repeat")
			}
			action(locRestore)
			state, e := m.Inspect(dir)
			if e != nil || state.HasPatchedFiles {
				t.Fatal("restore", e)
			}
		})
	}
}
