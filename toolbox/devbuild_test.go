package toolbox

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

func TestDevBuildBadge(t *testing.T) {
	p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionCN}
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	r, found := v.Find("DEV BUILD")
	if found != noyabox.DevBuild {
		t.Fatalf("badge visible = %v, devbuild = %v", found, noyabox.DevBuild)
	}
	if !found {
		return
	}
	name, ok := v.Find(noyabox.NameEN)
	if !ok || r.X < name.X+name.W || r.Y < 0 || r.Y+r.H > toolbarHeight || r.W <= 0 || r.H <= 0 {
		t.Fatalf("unexpected badge bounds %+v", r)
	}
	for _, open := range []*bool{&p.tools, &p.diagnostics, &p.settingsOpen} {
		*open = true
		p.publish()
		v.Frame()
		if bounds, ok := v.Find("DEV BUILD"); !ok || bounds != r {
			t.Fatalf("development badge moved: %v", bounds)
		}
		*open = false
		p.publish()
	}
}
