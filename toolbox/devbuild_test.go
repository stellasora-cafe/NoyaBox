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
	if r.X != 12 || r.Y != 6 || r.W <= 0 || r.H <= 0 {
		t.Fatalf("unexpected badge bounds %+v", r)
	}
	for _, open := range []*bool{&p.tools, &p.diagnostics, &p.settingsOpen} {
		*open = true
		p.publish()
		v.Frame()
		// Sample the opaque background inside the badge to catch modal dimming.
		color := v.Image().RGBAAt(int(r.X+5), int(r.Y+4))
		if color.R != 0x20 || color.G != 0x28 || color.B != 0x38 {
			t.Fatalf("badge covered by modal: %v", color)
		}
		*open = false
		p.publish()
	}
}
