// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

type launcherAppearance struct {
	Dark       bool           `json:"dark"`
	HideNews   bool           `json:"hideNews"`
	HideQuick  bool           `json:"hideQuick"`
	Home       launcherRegion `json:"home"`
	SeenUpdate string         `json:"seenUpdate,omitempty"`
}

const appearanceFile = "stella-appearance.json"

func readAppearance(dir string) launcherAppearance { v, _ := loadAppearance(dir); return v }
func loadAppearance(dir string) (v launcherAppearance, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, appearanceFile))
	if err == nil {
		err = json.Unmarshal(raw, &v)
	}
	if err != nil {
		return launcherAppearance{}, evidence.Capture(err)
	}
	if !v.Home.valid() {
		v.Home = ""
	}
	return v, nil
}

func (a launcherAppearance) startRegion(dir, explicit string) launcherRegion {
	if explicit == "" && a.Home != "" {
		return a.Home
	}
	return initialRegion(dir, explicit)
}

func (p *panel) saveAppearance() {
	raw, err := json.Marshal(p.appearance)
	if err == nil {
		err = os.WriteFile(filepath.Join(p.dataDirectory, appearanceFile), raw, 0600)
	}
	if err != nil {
		p.reports.Note("config", "failed", err.Error())
		p.status = "无法保存界面偏好，本次仍可使用。"
	}
	p.publish()
}

func (p *panel) skin() *ui.Theme { return p.theme(p.appearance.Dark) }

type gamePaths [len(launcherRegions)]string

type clientInfo struct {
	directory, version, pending, latest          string
	transfer                                     string
	installed, modified, running, started, steam bool
	locationRevision                             uint64
}

func (c clientInfo) local() bool {
	return c.installed || c.version != "" || c.pending != "" || c.transfer != ""
}
func (c clientInfo) installTarget() bool { return c.directory != "" && !c.local() }

type gameOverview struct {
	current clientInfo
	clients [len(launcherRegions)]clientInfo
	waiting bool
}

func (g gameOverview) client(region launcherRegion) clientInfo {
	for i, r := range launcherRegions {
		if r == region {
			return g.clients[i]
		}
	}
	return clientInfo{}
}

func (g gameOverview) multiple() bool {
	// An empty destination is not in the picker. Still let the user get
	// back to the one client already installed or downloading.
	n := 0
	if !g.current.local() {
		n++
	}
	for _, c := range g.clients {
		if c.local() {
			n++
		}
	}
	return n > 1
}

func (p *panel) games() gameOverview {
	g := gameOverview{current: clientInfo{directory: p.directory, version: p.version, pending: p.pending, latest: p.latest, installed: p.installed, steam: p.steam, modified: p.modified}, waiting: p.launchRequested}
	for i, r := range launcherRegions {
		var c clientInfo
		if r == p.region {
			c = g.current
		} else if e := p.regionCache[r]; e != nil {
			l := e.local
			c = clientInfo{directory: l.directory, version: l.version, pending: l.pending, latest: e.remote.Version, installed: l.installed, steam: l.steam, modified: l.modified}
		}
		if e := p.regionCache[r]; e != nil {
			c.locationRevision = e.locationRevision
		}
		if t := p.transfers[r]; t != nil {
			c.transfer = t.action
		}
		c.started = c.directory != "" && p.receipt == (launchReceipt{r, c.directory})
		c.running = c.started || c.directory != "" && p.running[i] == c.directory
		g.clients[i] = c
		if r == p.region {
			g.current = c
		}
	}
	return g
}

func (p *panel) preferLocalGame() {
	g := p.games()
	if g.current.local() || !p.canSwitchRegion() || g.waiting {
		return
	}
	for i, c := range g.clients {
		if c.local() {
			p.switchRegion(launcherRegions[i])
			return
		}
	}
}

func (c clientInfo) ready() bool {
	return c.transfer == "" && c.pending == "" && !c.modified && !c.running &&
		(c.steam || c.version != "" && !newerVersion(c.latest, c.version))
}

func (p *panel) selectLocalGame(target launcherRegion, launch bool) {
	g := p.games()
	c := g.client(target)
	if !p.canSwitchRegion() || g.waiting || !c.local() || (launch && (!c.ready() || p.appearance.HideQuick)) {
		return
	}
	p.switchRegion(target)
	// Use the shortcut path, including its on-disk refresh and all patch,
	// update and incomplete-operation guards.
	if launch && p.region == target && p.games().current.ready() {
		p.requestGameLaunch()
	}
	p.publish()
}

func (p *panel) gameDirectories() (dirs gamePaths) {
	for i, c := range p.games().clients {
		if c.steam || c.version != "" {
			dirs[i] = c.directory
		}
	}
	return dirs
}

// Keep at most one probe in flight. Only a path still selected for that
// region can light its indicator. Window timers and model writes stay on UI.
func (p *panel) observeGames() {
	c, v := ui.Current(), p.signals
	var stop func()
	var poll func()
	schedule := func() { stop = c.After(3*time.Second, poll) }
	poll = func() {
		dirs := p.gameDirectories()
		if dirs == (gamePaths{}) || p.window == nil || p.window.IsMinimized() {
			schedule()
			return
		}
		go func() {
			var running gamePaths
			for i, dir := range dirs {
				if dir != "" && launcherRegions[i].profile().matchGameProcess(dir, false) {
					running[i] = dir
				}
			}
			c.Post(func() {
				if p.signals != v || p.parent.Err() != nil {
					return
				}
				if dirs == p.gameDirectories() && p.running != running {
					p.running = running
					p.publish()
				}
				schedule()
			})
		}()
	}
	stop = c.After(0, poll)
	ui.OnCleanup(func() { stop() })
}
