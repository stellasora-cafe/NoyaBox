package toolbox

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/jploc"
)

func TestAdaptiveVersionView(t *testing.T) {
	for _, region := range []launcherRegion{regionCN, regionBili, regionJP} {
		t.Run(string(region), func(t *testing.T) {
			dir := t.TempDir()
			p := &panel{region: region, locPage: true, tools: true, directory: dir, dataDirectory: dir, theme: func(bool) *ui.Theme { return ui.LightTheme() }}
			s := locSnapshot{region: region, dir: dir,
				base:           jploc.AdaptiveInfo{Game: "3.1.0", Client: "3.0.0", Revision: 2, Baseline: "123"},
				adaptiveOnline: true,
				local:          jploc.InstallStatus{Local: jploc.LocalInfo{GameVersion: "3.1.0", ClientVersion: "3.0.0", ResVer: "123"}},
				latest:         jploc.Latest{ReleaseID: "old", GameVersion: "2.3.0", ResVer: "122"},
			}
			p.locStatus = s
			view := ui.NewTester(p.view, launcherWidth, launcherHeight)
			want := func(label string) {
				t.Helper()
				if _, ok := view.Find(label); !ok {
					t.Fatalf("missing %q: %v", label, view.Texts())
				}
			}
			want(locAdaptive)
			if text := strings.Join(view.Texts(), " "); strings.Contains(text, "2.3.0") || !strings.Contains(text, "3.1.0 第 2 版") {
				t.Fatal(text)
			}
			update := func() { p.locStatus = s; p.publish(); view.Frame() }
			s.probe.Status = jploc.ProbeMaintenance
			update()
			want(locPreload)
			s.adaptive = true
			update()
			want("等待游戏更新")
			s.probe.Status = jploc.ProbeMatch
			s.baseChanged = true
			s.local.HasPatchedFiles = true
			s.local.BackupComplete = true
			update()
			want("还原并准备更换基础包")
			s.local.HasPatchedFiles = false
			s.base = jploc.AdaptiveInfo{}
			s.adaptive = false
			s.adaptiveOnline = false
			update()
			want("等待适配")
			if button, ok := view.AccessNamed("等待适配"); !ok || !button.Disabled {
				t.Fatal("offered stale manifest")
			}
			p.directory = t.TempDir()
			p.locLoading = true
			update()
			want("正在检查补丁…")
			if strings.Contains(strings.Join(view.Texts(), " "), "2.3.0") {
				t.Fatal("stale release displayed after switching directories")
			}
			checkBindings(t, view)
		})
	}
}
