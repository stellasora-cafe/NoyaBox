// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
)

type launcherAppearance struct {
	Dark      bool           `json:"dark"`
	HideNews  bool           `json:"hideNews"`
	HideQuick bool           `json:"hideQuick"`
	Home      launcherRegion `json:"home"`
}

const appearanceFile = "stella-appearance.json"

func readAppearance(dir string) (v launcherAppearance) {
	raw, err := os.ReadFile(filepath.Join(dir, appearanceFile))
	if err != nil || json.Unmarshal(raw, &v) != nil {
		return launcherAppearance{}
	}
	if v.Home != regionCN && v.Home != regionJP {
		v.Home = ""
	}
	return v
}

func (a launcherAppearance) startRegion(dir, explicit string) launcherRegion {
	if explicit == "" && a.Home != "" {
		return a.Home
	}
	return initialRegion(dir, explicit)
}

func (p *panel) saveAppearance() {
	raw, err := json.Marshal(p.appearance)
	if err != nil || os.WriteFile(filepath.Join(p.dataDirectory, appearanceFile), raw, 0600) != nil {
		p.status = "无法保存界面偏好，本次仍可使用。"
	}
	p.publish()
}

func (p *panel) skin() *ui.Theme { return p.theme(p.appearance.Dark) }

// This is the list of packages with a working launcher backend. A reserved
// slot in the download catalogue must never resolve to the CN profile.
var launcherRegions = [...]launcherRegion{regionCN, regionJP}

type gamePaths [len(launcherRegions)]string

// Inspect inactive installations without fetching remote files. Do not
// override an explicit shortcut or a choice made during discovery.
func (p *panel) discoverGames(autoSelect bool) {
	selected, dir, ctx := p.regionCtx, p.dataDirectory, p.parent
	for _, r := range launcherRegions {
		if r == p.region {
			continue
		}
		go func() {
			profile := r.profile()
			local := profile.inspectLocal(resolveInstallDirectory(dir, profile))
			p.render(ctx, func() {
				if p.regionCache[r] == nil && local.directory != "" {
					p.regionCache[r] = &regionCacheEntry{local: local}
				}
				if autoSelect && selected == p.regionCtx && !p.regionsOpen && !p.tools && !p.settingsOpen && !p.diagnostics {
					p.preferLocalGame()
				}
			})
		}()
	}
}

type clientInfo struct {
	directory, version, pending, latest   string
	installed, modified, running, started bool
}

func (c clientInfo) local() bool { return c.installed || c.version != "" || c.pending != "" }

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
	n := 0
	for _, c := range g.clients {
		if c.local() {
			n++
		}
	}
	return n > 1
}

func (p *panel) games() gameOverview {
	g := gameOverview{current: clientInfo{directory: p.directory, version: p.version, pending: p.pending, latest: p.latest, installed: p.installed, modified: p.modified}, waiting: p.launchRequested}
	for i, r := range launcherRegions {
		var c clientInfo
		if r == p.region {
			c = g.current
		} else if e := p.regionCache[r]; e != nil {
			l := e.local
			c = clientInfo{directory: l.directory, version: l.version, pending: l.pending, latest: e.remote.Version, installed: l.installed, modified: l.modified}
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
	return c.version != "" && c.pending == "" && !c.modified && !c.running && !newerVersion(c.latest, c.version)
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
		if c.version != "" {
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
