// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// tools/mygo-ui.ps1 supplies a private volume to the automation build.
var isolatedInstallRoot string

type installSearch struct {
	volumes  []string
	official func(regionProfile) string
}

func systemInstallSearch() installSearch {
	if isolatedInstallRoot != "" {
		return installSearch{volumes: []string{isolatedInstallRoot}}
	}
	return installSearch{fixedVolumes(), regionProfile.officialInstallPath}
}

func (profile regionProfile) defaultInstallDir(volume string) string {
	switch profile.id {
	case regionTW:
		return filepath.Join(volume, "StargazerGames", profile.tag)
	case regionBili:
		return filepath.Join(volume, "bilibili Game", "StellaSora", profile.tag)
	}
	return filepath.Join(volume, "YostarGames", profile.tag)
}

func (profile regionProfile) detectInstallations() []string {
	var dirs []string
	for _, local := range systemInstallSearch().candidates(profile) {
		dirs = append(dirs, local.directory)
	}
	return dirs
}

// Only inspect known locations. Folder names and executable names alone
// cannot distinguish the four StellaSora.exe and two xtlr.exe clients.
func (s installSearch) candidates(profile regionProfile) []regionLocalState {
	var matches []regionLocalState
	add := func(dir string) {
		if !filepath.IsAbs(dir) || profile.otherInstallTag(filepath.Base(dir)) {
			return
		}
		dir = filepath.Clean(dir)
		if slices.ContainsFunc(matches, func(other regionLocalState) bool { return sameDirectory(other.directory, dir) }) {
			return
		}
		if exe, err := os.Stat(filepath.Join(dir, profile.executable)); err != nil || !exe.Mode().IsRegular() {
			return
		}
		if local := profile.inspectLocal(dir); local.version != "" && local.pending == "" {
			matches = append(matches, local)
		}
	}
	for _, volume := range s.volumes {
		add(profile.defaultInstallDir(volume))
		add(filepath.Join(volume, profile.tag))
		add(filepath.Join(volume, "Games", profile.tag))
	}
	if s.official != nil {
		add(s.official(profile))
	}
	return matches
}

func resolveInstallDirectory(dataDirectory string, profile regionProfile) string {
	dir := savedInstallDirectory(dataDirectory, profile)
	if dir != "" {
		if local := profile.inspectLocal(dir); local.installed || local.pending != "" {
			return dir
		}
	}
	if dirs := profile.detectInstallations(); len(dirs) == 1 {
		return dirs[0]
	}
	return dir
}

type installScan struct {
	found     [len(launcherRegions)]regionLocalState
	ambiguous []string
}

func (s installSearch) scan(ctx context.Context, dataDir string, before gameOverview) (result installScan) {
	for i, r := range launcherRegions {
		if ctx.Err() != nil {
			break
		}
		profile := r.profile()
		dir := before.clients[i].directory
		if dir == "" {
			dir = savedInstallDirectory(dataDir, profile)
		}
		local := profile.inspectLocal(dir)
		if !local.installed && local.pending == "" {
			matches := s.candidates(profile)
			if len(matches) == 1 {
				local = matches[0]
			} else if len(matches) > 1 {
				result.ambiguous = append(result.ambiguous, packageName(r))
			}
		}
		result.found[i] = local
	}
	return
}

func (p *panel) discoverGames(autoSelect, manual bool) {
	if p.scanning || (manual && (!p.canSwitchRegion() || p.launchRequested)) {
		return
	}
	p.scanning = true
	p.publish()
	selected, dir, ctx, before := p.regionCtx, p.dataDirectory, p.parent, p.games()
	go func() {
		result := systemInstallSearch().scan(ctx, dir, before)
		p.render(ctx, func() {
			sameRegion := selected == p.regionCtx
			p.applyInstallScan(before, result, autoSelect && sameRegion, manual && sameRegion)
		})
	}()
}

func (p *panel) applyInstallScan(before gameOverview, result installScan, autoSelect, manual bool) {
	p.scanning = false
	current := p.games()
	awaitingDirectory := p.launchRequested && !current.current.local()
	if awaitingDirectory {
		p.launchRequested = false
	}
	for i, local := range result.found {
		r := launcherRegions[i]
		c, previous := current.clients[i], before.clients[i]
		// Never undo a new association, a launch, or work that finished
		// after the scan started. Version checks can change latest alone.
		if !local.loaded || c.directory != previous.directory || c.pending != previous.pending || c.version != previous.version ||
			c.running || c.modified || (r == p.region && (!p.canSwitchRegion() || p.launchRequested)) {
			continue
		}
		entry := p.regionCache[r]
		if entry == nil {
			entry = &regionCacheEntry{}
			p.regionCache[r] = entry
		}
		entry.local = local
		if r == p.region {
			p.directory, p.version, p.pending = local.directory, local.version, local.pending
			p.installed, p.folderExists = local.installed, local.folderExists
			if local.pending != previous.pending {
				p.status = local.status
			}
		}
		if v := p.signals; v != nil && p.regionsOpen {
			if d := v.download.Peek(); d.region == r && d.directory == previous.directory {
				v.download.Set(downloadDraft{r, local.directory})
			}
		}
	}
	if awaitingDirectory {
		p.requestLaunch(p.protectedRequested)
		return
	}
	if autoSelect && !p.regionsOpen && !p.tools && !p.settingsOpen && !p.diagnostics {
		p.preferLocalGame()
	}
	if manual && p.regionsOpen && p.signals != nil && !p.settingsOpen {
		count := 0
		for _, c := range p.games().clients {
			if c.local() {
				count++
			}
		}
		if len(result.ambiguous) > 0 {
			p.alertTitle = "检测到同一区服的多个副本"
			p.alertMessage = strings.Join(result.ambiguous, "、") + "有多个安装目录，请用「导入已有游戏」选择要关联的副本。"
		} else if count == 0 {
			p.alertTitle, p.alertMessage = "未检测到游戏", "请用「导入已有游戏」选择游戏所在的文件夹。"
		} else {
			p.signals.downloadTab.Set(1)
			p.outcome = actionNotice{title: fmt.Sprintf("已检测到 %d 个本机游戏", count)}
		}
	}
}
