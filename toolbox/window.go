// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
	"github.com/stellasora-cafe/noyabox/jploc"
)

const pendingName = ".camp-stella-install"
const installGame = "安装游戏"
const repairGame = "修复游戏"
const updateGame = "更新游戏"
const shortcutGame = "创建桌面快捷方式"
const launcherWidth = 1280
const launcherHeight = launcherWidth * 9 / 16
const launcherMinWidth = 840
const launcherMinHeight = 540

// Open creates a native local toolbox window. The host supplies its theme.
func Open(parent context.Context, dataDirectory string, theme func(bool) *ui.Theme) *mygo.Window {
	window, _ := OpenWithGameLaunch(parent, dataDirectory, theme, false)
	return window
}

// OpenWithGameLaunch opens the toolbox and returns a callback that requests a
// game launch. Call the callback on the main thread, for example from
// Application.OnSecondInstance.
func OpenWithGameLaunch(parent context.Context, dataDirectory string, theme func(bool) *ui.Theme, launchOnOpen bool) (*mygo.Window, func()) {
	region := ""
	if launchOnOpen {
		region = "cn"
	}
	window, request := OpenRegion(parent, dataDirectory, theme, launchOnOpen, region)
	return window, func() { request("cn", true) }
}

// OpenRegion accepts an optional region override and returns a main-thread
// callback for subsequent region selections and launch requests.
func OpenRegion(parent context.Context, dataDirectory string, theme func(bool) *ui.Theme, launchOnOpen bool, region string) (*mygo.Window, func(string, bool)) {
	window, request := OpenLauncher(parent, dataDirectory, theme, launchOnOpen, region, false)
	return window, func(region string, launch bool) { request(region, launch, false) }
}
func OpenLauncher(parent context.Context, dataDirectory string, theme func(bool) *ui.Theme, launchOnOpen bool, region string, protected bool) (*mygo.Window, func(string, bool, bool)) {
	window, request, _ := OpenLauncherWithAlerts(parent, dataDirectory, theme, launchOnOpen, region, protected)
	return window, request
}

// OpenLauncherWithAlerts also returns a main-thread callback for host warnings.
func OpenLauncherWithAlerts(parent context.Context, dataDirectory string, theme func(bool) *ui.Theme, launchOnOpen bool, region string, protected bool) (*mygo.Window, func(string, bool, bool), func(string, string)) {
	return OpenResidentLauncher(parent, dataDirectory, theme, launchOnOpen, region, protected, false, nil)
}

// OpenResidentLauncher can start hidden for a Steam launch with a linked account.
func OpenResidentLauncher(parent context.Context, dataDirectory string, theme func(bool) *ui.Theme, launchOnOpen bool, region string, protected, hidden bool, migration *ProfileMigration) (*mygo.Window, func(string, bool, bool), func(string, string)) {
	ctx, cancel := context.WithCancel(parent)
	p := &panel{parent: ctx, dataDirectory: dataDirectory, theme: theme, animateUI: true}
	startup, configTrace := evidence.Begin(ctx, evidence.Patch{}, nil)
	evidence.Phase(startup, "app", "config")
	appearance, configErr := loadAppearance(dataDirectory)
	p.appearance = appearance
	var configFailure *d.Snapshot
	if configErr != nil && !os.IsNotExist(configErr) {
		snap := localFailure(configTrace, configErr, "界面设置无法读取，已使用默认设置。")
		configFailure = &snap
	} else {
		configTrace.Finish("ok", nil)
	}
	ready := migration == nil && HasToolboxConsent(dataDirectory)
	if ready {
		p.loadPreferences()
	}
	var tray *mygo.Tray
	start := func() {
		if !ready {
			p.loadPreferences()
			ready = true
		}
		p.initReports()
		defer p.reports.Guard(nil, "startup", "")
		if configFailure != nil {
			p.reports.Record(*configFailure, 0)
		} else {
			p.reports.Note("config", "ok", "配置已加载")
		}
		tray = p.installTray()
		if tray != nil {
			p.reports.Note("tray", "ok", "托盘已创建")
		}
		if tray == nil && hidden {
			p.window.Show()
		}
		if HasCampConsent(dataDirectory) {
			p.startCamp(false)
		}
		p.switchRegion(p.appearance.startRegion(dataDirectory, region))
		p.startToolboxUpdates()
		p.watchWindow(ctx)
		p.loadGames(region == "" && !launchOnOpen, false, p.publishRegionResult)
		if launchOnOpen {
			p.requestLaunch(protected)
		}
	}
	window := mygo.NewWindow(mygo.WindowOptions{
		Hidden: hidden && ready,
		Title:  noyabox.NameZH, Width: launcherWidth, Height: launcherHeight, UseContentSize: true,
		TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true,
		MinWidth: launcherMinWidth, MinHeight: launcherMinHeight, StateKey: "launcher",
		DisableFullScreen: true,
		Content: ui.View(func() {
			p.launcherMigration(migration, mygo.App.Quit, func() {
				p.launcherConsent(ready, start, mygo.App.Quit, func() {
					p.view()
					p.observeGames()
				})
			})
		}),
	})
	p.window = window
	if err := window.SetIcon(logoPNG); err != nil {
		p.record("设置窗口图标", err.Error())
	}
	window.OnMaximize(func() { p.maximized = true; p.publish() })
	window.OnUnmaximize(func() { p.maximized = false; p.publish() })
	p.maximized = window.IsMaximized()
	window.OnClose(func(event *mygo.CloseEvent) {
		if p.installingUpdate && !p.restarting {
			event.PreventDefault()
			return
		}
		if migration != nil && migration.busy != nil && migration.busy.Peek() {
			event.PreventDefault()
			return
		}
		if !ready {
			return
		}
		if !event.Quitting && !p.tracker.closing && tray != nil && tray.Visible() {
			event.PreventDefault()
			window.Hide()
			return
		}
		if p.stopGameActions() {
			p.quitAfterActions = event.Quitting
			event.PreventDefault()
		} else if p.tracker.stopBeforeClose() {
			event.PreventDefault()
		}
	})
	window.OnClosed(func() {
		cancel()
		if p.reports != nil {
			select {
			case <-p.reports.Done():
			case <-time.After(600 * time.Millisecond):
			}
		}
		if tray != nil {
			tray.Destroy()
		}
	})
	if ready {
		start()
	}
	return window, func(requested string, launch, safe bool) {
			if !ready {
				region, launchOnOpen, protected = requested, launch, safe
				return
			}
			if requested != "" {
				p.switchRegion(launcherRegion(requested))
			}
			if launch && (requested == "" || launcherRegion(requested) == p.region) {
				p.requestLaunch(safe)
			}
		}, func(title, message string) {
			p.alertTitle, p.alertMessage = title, message
			p.publish()
		}
}

func (p *panel) loadPreferences() {
	dataDirectory := p.dataDirectory
	p.locSettings = loadPatchSettings(dataDirectory, regionJP)
	p.cnLocSettings = loadPatchSettings(dataDirectory, regionCN)
	p.tracker = newTracker(p, dataDirectory)
	p.rateFile = filepath.Join(dataDirectory, "stella-download-limit")
	if saved, err := os.ReadFile(p.rateFile); err == nil {
		rate, _ := strconv.Atoi(string(saved))
		switch rate {
		case 1, 5, 10, 25, 50:
			p.rateLimit = rate
		}
	}
	p.limiter.setLimit(p.rateLimit)
	p.launchMode = readLaunchMode(dataDirectory)
	p.checkFile = filepath.Join(dataDirectory, "stella-launch-check")
	p.launchCheck = readLaunchCheck(dataDirectory)
}

func initialRegion(dataDirectory, region string) launcherRegion {
	selected := launcherRegion(region)
	if selected == "" {
		saved, _ := os.ReadFile(filepath.Join(dataDirectory, "stella-launcher-region"))
		selected = launcherRegion(saved)
	}
	if !selected.valid() {
		selected = regionCN
	}
	return selected
}

func readLaunchCheck(dataDirectory string) string {
	if saved, err := os.ReadFile(filepath.Join(dataDirectory, "stella-launch-check")); err == nil {
		switch mode := string(saved); mode {
		case remoteCheck, executableCheck:
			return mode
		}
	}
	return ""
}

func savedInstallDirectory(dataDirectory string, profile regionProfile) string {
	if saved, err := os.ReadFile(filepath.Join(dataDirectory, profile.pathFile)); err == nil && filepath.IsAbs(string(saved)) {
		return string(saved)
	}
	return ""
}

func (p *panel) profile() regionProfile { return p.region.profile() }
func (p *panel) regionLabel() string    { return p.profile().label }
func (p *panel) canSwitchRegion() bool {
	return !p.installingUpdate && p.cancel == nil && !p.confirmingWrite && p.launchDecision == nil
}

const (
	presentationTTL = 15 * time.Minute
	gameVersionTTL  = 5 * time.Minute
)

// The UI thread owns both the active view and the cached regional state.
type regionCacheEntry struct {
	locationRevision  uint64
	transferNotice    actionNotice
	patchLaunchMode   string
	wallpaper         wallpaperPresentation
	wallpaperAt       time.Time
	wallpaperLoading  bool
	banners           []eventBanner
	carousel          bannerCarousel
	news              []announcementGroup
	newsAt            int
	operationsAt      time.Time
	operationsLoading bool

	remote           gameVersion
	gameUpdate       string
	versionCheckedAt time.Time
	versionLoading   bool
	local            regionLocalState
}

type regionLocalState struct {
	directory, version, pending, status              string
	installed, folderExists, modified, loaded, steam bool
}

func (p *panel) saveLocalState() {
	if entry := p.regionCache[p.region]; entry != nil {
		entry.local = regionLocalState{
			directory: p.directory, version: p.version, pending: p.pending, status: p.status,
			installed: p.installed, steam: p.steam, folderExists: p.folderExists, modified: p.modified, loaded: true,
		}
	}
}

func (p *panel) switchRegion(region launcherRegion) {
	if !p.selectRegion(region) {
		return
	}
	if p.window == nil {
		p.checking, p.startupChecking = false, false
		return
	}
	p.startBannerRotation()
	p.refreshRegion(time.Now(), p.publishRegionResult)
	p.publish()
}

func (p *panel) selectRegion(region launcherRegion) bool {
	if !p.canSwitchRegion() || region == p.region || !region.valid() {
		return false
	}
	if p.regionCache == nil {
		p.regionCache = make(map[launcherRegion]*regionCacheEntry, len(launcherRegions))
	}
	if p.region != "" {
		entry := p.regionCache[p.region]
		if entry == nil {
			entry = &regionCacheEntry{}
			p.regionCache[p.region] = entry
		}
		p.savePresentationState(entry)
		entry.remote.Version, entry.remote.Params, entry.gameUpdate = p.latest, p.params, p.gameUpdate
		if entry.local.loaded {
			p.saveLocalState()
		}
	}
	if p.tools {
		p.closeTools()
	} else {
		p.stopLocRefresh()
	}
	if p.cancelRegion != nil {
		p.cancelRegion()
	}
	p.cancelBannerRotation = nil
	parent := p.parent
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	p.regionCtx, p.cancelRegion, p.region = ctx, cancel, region
	profile := p.profile()
	entry := p.regionCache[region]
	if entry == nil {
		entry = &regionCacheEntry{}
		p.regionCache[region] = entry
	}
	p.phase, p.action, p.speed, p.fraction, p.launchRequested = "", "", "", 0, false
	p.outcome, entry.transferNotice = entry.transferNotice, actionNotice{}
	p.background, p.noticeHTML = entry.wallpaper.bitmap, entry.wallpaper.notice
	p.banners, p.carousel, p.news, p.newsAt = entry.banners, entry.carousel, entry.news, entry.newsAt
	p.carousel.drag, p.carousel.hovered = ui.Point{}, false
	if now := time.Now(); p.carousel.due.Before(now) {
		p.carousel.due = now.Add(p.carousel.interval)
	}
	p.latest, p.params, p.gameUpdate = entry.remote.Version, entry.remote.Params, entry.gameUpdate
	p.checking, p.startupChecking = entry.versionLoading, entry.versionLoading && p.latest == ""
	local := entry.local
	p.directory, p.version, p.pending, p.status = local.directory, local.version, local.pending, local.status
	p.installed, p.folderExists, p.modified, p.steam = local.installed, local.folderExists, local.modified, local.steam
	p.settings = filepath.Join(p.dataDirectory, profile.pathFile)
	if !local.loaded {
		p.directory = savedInstallDirectory(p.dataDirectory, profile)
		p.refresh()
	}
	if err := os.WriteFile(filepath.Join(p.dataDirectory, "stella-launcher-region"), []byte(region), 0600); err != nil {
		p.status = "无法保存所选区服。"
		p.saveLocalState()
	}
	return true
}

func (p *panel) savePresentationState(entry *regionCacheEntry) {
	entry.wallpaper.bitmap, entry.wallpaper.notice = p.background, p.noticeHTML
	entry.banners, entry.carousel, entry.news, entry.newsAt = p.banners, p.carousel, p.news, p.newsAt
}

func (p *panel) startBannerRotation() {
	if p.cancelBannerRotation != nil {
		p.cancelBannerRotation()
		p.cancelBannerRotation = nil
	}
	if p.window != nil && len(p.banners) > 1 && p.carousel.interval > 0 {
		ctx, cancel := context.WithCancel(p.regionCtx)
		p.cancelBannerRotation = cancel
		go p.rotateBanners(ctx)
	}
}

// Requests follow the window lifetime. Switching regions cancels the outgoing
// carousel and dialog callbacks while in-flight requests can warm its cache.
func (p *panel) publishRegionResult(apply func()) {
	p.render(p.parent, apply)
}

func (p *panel) refreshRegion(now time.Time, publish func(func())) {
	profile := p.profile()
	entry := p.regionCache[profile.id]
	// Bilibili carries the CN content, but has its own package and updater.
	presentationProfile := profile
	if profile.id == regionBili {
		presentationProfile = cnProfile
	}
	ctx := p.parent
	if !entry.wallpaperLoading && now.Sub(entry.wallpaperAt) >= presentationTTL {
		entry.wallpaperLoading = true
		current, dataDirectory := entry.wallpaper, p.dataDirectory
		ctx, trace := p.reports.Begin(ctx, "other", string(profile.id), evidence.Patch{})
		evidence.Phase(ctx, "app", "artwork")
		go func() {
			defer p.reports.Guard(trace, "other", string(profile.id))
			apply := func(wallpaper wallpaperPresentation) {
				entry.wallpaper = wallpaper
				if p.region == profile.id {
					p.background, p.noticeHTML = wallpaper.bitmap, wallpaper.notice
				}
			}
			wallpaper, ok := presentationProfile.loadBackground(ctx, dataDirectory, current, func(cached wallpaperPresentation) {
				publish(func() { apply(cached) })
			})
			publish(func() {
				entry.wallpaperLoading = false
				if ok {
					trace.Finish("ok", nil)
				} else {
					trace.Finish("skipped", nil)
				}
				if ok {
					entry.wallpaperAt = time.Now()
				}
				apply(wallpaper)
			})
		}()
	}
	if !entry.operationsLoading && now.Sub(entry.operationsAt) >= presentationTTL {
		entry.operationsLoading = true
		dataDir := p.dataDirectory
		go func() {
			presentation, err := presentationProfile.loadNews(ctx, dataDir, func(news []announcementGroup) {
				publish(func() {
					active := p.region == profile.id
					if active {
						entry.newsAt = p.newsAt
					}
					entry.applyNews(news)
					if active {
						p.news, p.newsAt = entry.news, entry.newsAt
					}
				})
			})
			publish(func() {
				entry.operationsLoading = false
				if err != nil {
					return
				}
				active := p.region == profile.id
				if presentation.bannersOK {
					entry.operationsAt = time.Now()
				}
				if presentation.bannersOK || len(entry.banners) == 0 {
					if active {
						entry.carousel = p.carousel
					}
					entry.banners = presentation.banners
					index := min(entry.carousel.index, max(0, len(entry.banners)-1))
					interval := presentation.interval
					entry.carousel = bannerCarousel{index: index, previous: index, interval: interval, due: time.Now().Add(interval)}
					if active {
						p.banners, p.carousel = entry.banners, entry.carousel
						p.startBannerRotation()
					}
				}
			})
		}()
	}
	if now.Sub(entry.versionCheckedAt) >= gameVersionTTL {
		p.checkRegionVersion(false, publish)
	}
}

func (entry *regionCacheEntry) applyNews(news []announcementGroup) {
	category := ""
	if entry.newsAt < len(entry.news) {
		category = entry.news[entry.newsAt].Name
	}
	entry.news, entry.newsAt = news, 0
	for i, group := range entry.news {
		if group.Name == category {
			entry.newsAt = i
			break
		}
	}
}

func (p *panel) checkRegionVersion(interactive bool, publish func(func())) {
	profile, ctx := p.profile(), p.parent
	entry := p.regionCache[profile.id]
	if entry.versionLoading || p.steam {
		return
	}
	entry.versionLoading = true
	p.checking, p.startupChecking = true, p.latest == ""
	if interactive {
		p.refresh()
		entry.gameUpdate = profile.label + "游戏：正在检查…"
		p.gameUpdate = entry.gameUpdate
	}
	go func() {
		remote, err := profile.latestGame(ctx)
		publish(func() {
			entry.versionLoading = false
			active := p.region == profile.id
			version := entry.local.version
			if active {
				version = p.version
			}
			if err == nil {
				entry.remote, entry.versionCheckedAt = remote, time.Now()
				if interactive || entry.gameUpdate != "" {
					entry.gameUpdate = gameVersionStatus(profile.label, remote.Version, version)
				}
			} else if interactive {
				entry.gameUpdate = profile.label + "游戏：查询失败，请检查网络后重试。"
			}
			if active {
				p.latest, p.params, p.gameUpdate = entry.remote.Version, entry.remote.Params, entry.gameUpdate
				p.checking, p.startupChecking = false, false
			}
			if interactive && active {
				p.record("检查游戏更新", entry.gameUpdate)
			}
			if active && p.launchRequested {
				p.launchRequested = false
				p.requestLaunch(p.protectedRequested)
			}
		})
	}()
}

func gameVersionStatus(label, remote, local string) string {
	prefix := label + "游戏："
	switch {
	case local == "":
		return prefix + "最新版本 " + remote
	case newerVersion(remote, local):
		return prefix + "可更新至 " + remote
	default:
		return prefix + "已是最新版本 " + local
	}
}

type panel struct {
	campLink
	toolboxUpdater
	quitAfterActions                    bool
	transfers                           map[launcherRegion]*gameTransfer
	limiter                             downloadLimiter
	scanning                            bool
	gameLoadID                          uint64
	animateUI                           bool
	receipt                             launchReceipt
	outcome                             actionNotice
	maximized                           bool
	regionsOpen                         bool
	appearance                          launcherAppearance
	running                             gamePaths
	signals                             *viewSignals
	launchDecision                      *launchDecision
	locSettings                         locSettings
	cnLocSettings                       locSettings
	biliLocSettings                     locSettings
	locPage                             bool
	locStatus                           locSnapshot
	locDiagnosticRegion                 launcherRegion
	locDiagnostic, locDiagnosticDir     string
	cancelLocRefresh                    context.CancelFunc
	locEpoch                            int
	locLoading                          bool
	region                              launcherRegion
	regionCtx                           context.Context
	cancelRegion                        context.CancelFunc
	cancelBannerRotation                context.CancelFunc
	regionCache                         map[launcherRegion]*regionCacheEntry
	dataDirectory                       string
	params                              []string
	noticeHTML                          string
	tracker                             *trackerController
	parent                              context.Context
	window                              *mygo.Window
	theme                               func(bool) *ui.Theme
	settings                            string
	directory                           string
	version                             string
	status                              string
	installed                           bool
	steam                               bool
	folderExists                        bool
	modified                            bool
	cancel                              context.CancelFunc
	confirmingWrite                     bool
	writeTitle, writeDetail, writeLabel string
	answerWrite                         func(bool)
	alertTitle, alertMessage            string
	background                          *ui.Bitmap
	banners                             []eventBanner
	carousel                            bannerCarousel
	news                                []announcementGroup
	newsAt                              int
	latest                              string
	checking                            bool
	startupChecking                     bool
	launchRequested                     bool
	protectedRequested                  bool
	settingsOpen                        bool
	toolboxChecking                     bool
	gameUpdate                          string
	toolboxUpdate                       string
	releaseURL                          string
	pending                             string
	phase                               string
	fraction                            float64
	action                              string
	tools                               bool
	rateFile                            string
	rateLimit                           int
	speed                               string
	checkFile                           string
	launchMode                          string
	launchCheck                         string
	diagnostics                         bool
	reportUI
	history []diagnosticEvent
}

func (p *panel) requestGameLaunch() { p.requestLaunch(false) }
func (p *panel) requestLaunch(protected bool) {
	if !p.canRunAction() {
		return
	}
	p.closeTools()
	p.diagnostics, p.settingsOpen, p.regionsOpen = false, false, false
	defer p.publish()
	// A shortcut can arrive before the background scan has finished.
	// Reuse the pending-launch state so the same Cancel button works.
	if p.scanning && !p.games().current.local() {
		p.protectedRequested = protected || (p.launchRequested && p.protectedRequested)
		p.launchRequested = true
		p.status = "正在检测游戏目录…"
		return
	}
	p.refresh()
	switch {
	case p.pending != "":
		return
	case p.steam:
		p.run(launchGameAction)
	case p.version == "" && p.installed:
		p.status = "请先修复游戏。"
	case p.version == "":
		p.status = "请先安装游戏或选择已有的游戏目录。"
	case p.startupChecking:
		p.protectedRequested = protected || (p.launchRequested && p.protectedRequested)
		p.launchRequested = true
		p.status = "正在检查游戏版本…"
	case newerVersion(p.latest, p.version):
		p.modified = false
		p.status = "请先更新游戏至 " + p.latest + "。"
	default:
		if protected {
			p.run(protectedLaunchAction)
		} else {
			p.run(launchGameAction)
		}
	}
}

func (p *panel) refresh() {
	local := p.profile().inspectLocal(p.directory)
	p.directory, p.steam = local.directory, local.steam
	p.version, p.installed, p.folderExists, p.pending = local.version, local.installed, local.folderExists, local.pending
	if local.pending != "" {
		p.status = local.status
	}
	p.saveLocalState()
}

func (profile regionProfile) inspectLocal(directory string) (local regionLocalState) {
	local.directory, local.loaded = directory, true
	if steamGlobalPath(directory) {
		// A missing Steam install must never become a Yostar download target.
		if profile.id == regionEN && steamGlobalInstalled(directory) {
			local.steam, local.installed, local.folderExists = true, true, true
		} else {
			local.directory = ""
		}
		return
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return
	}
	defer root.Close()
	local.folderExists = true
	if m, err := profile.localManifest(root); err == nil {
		local.version, local.installed = m.Version, true
	} else {
		match, err := profile.matchingInstallMetadata(root)
		if err != nil {
			return
		}
		_, cfgErr := root.Stat(configName)
		local.installed = match || cfgErr == nil
	}
	if marker, err := root.ReadFile(pendingName); err == nil {
		local.pending = string(marker)
		switch local.pending {
		case installGame, repairGame, updateGame, uninstallGame:
		default:
			local.pending = repairGame
		}
		if profile.id == regionBili && local.pending == installGame {
			local.installed, local.version = false, ""
		}
		local.status = "上次" + local.pending + "尚未完成。"
	}
	return
}

func (p *panel) choose() {
	p.chooseLocation(p.region)
}

func (p *panel) useDirectory(directory string) {
	// Choosing even the same empty path supersedes an in-flight search.
	p.regionCache[p.region].locationRevision++
	p.outcome = actionNotice{}
	p.modified = false
	p.directory = directory
	if p.locPage {
		p.refreshLoc()
	}
	p.status = ""
	p.refresh()
	if err := os.WriteFile(p.settings, []byte(p.directory), 0600); err != nil {
		p.status = "无法记住安装目录，本次仍可使用。"
	}
	p.saveLocalState()
}

// Validate the resolved destination, including an existing child installation
// when a user picks its parent in the directory dialog.
func (profile regionProfile) selectedDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("请选择绝对路径")
	}
	path = filepath.Clean(path)
	if profile.id == regionEN && steamCommon(path) {
		if dir := filepath.Join(path, steamGlobalDir); profile.inspectLocal(dir).steam {
			if other := profile.inspectLocal(filepath.Join(path, profile.tag)); other.installed || other.pending != "" {
				return "", errTwoGlobalInstalls
			}
			return dir, nil
		}
	}
	if steamGlobalPath(path) {
		if !profile.inspectLocal(path).steam {
			return "", errors.New("请选择已安装的 Steam 版国际服游戏目录。")
		}
		return path, nil
	}
	if profile.otherInstallTag(filepath.Base(path)) {
		return "", errors.New("所选目录属于其他区服，请选择" + profile.label + "游戏目录")
	}
	if profile.id == regionBili {
		for _, dir := range []string{path, filepath.Join(path, profile.tag), filepath.Join(path, "StellaSora", profile.tag)} {
			if local := profile.inspectLocal(dir); local.version != "" || local.pending != "" || local.installed {
				return dir, nil
			}
		}
		for _, name := range []string{profile.executable, "xtlr_Data/app.info"} {
			if _, err := os.Stat(filepath.Join(path, name)); !errors.Is(err, fs.ErrNotExist) {
				return "", errors.New("所选目录不是有效的 B服游戏目录")
			}
		}
	}
	if _, err := os.Stat(filepath.Join(path, "xtlr_Data", "app.info")); err == nil {
		if root, err := os.OpenRoot(path); err == nil {
			bili := jploc.IsBiliApp(root)
			root.Close()
			if bili {
				return "", errors.New("所选目录属于 B服，请选择" + profile.label + "游戏目录")
			}
		}
	}
	_, cfgErr := os.Stat(filepath.Join(path, configName))
	_, manifestErr := os.Stat(filepath.Join(path, manifestName))
	if errors.Is(cfgErr, fs.ErrNotExist) && errors.Is(manifestErr, fs.ErrNotExist) && !strings.EqualFold(filepath.Base(path), profile.tag) {
		path = filepath.Join(path, profile.tag)
	}
	root, err := os.OpenRoot(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	match, err := profile.matchingInstallMetadata(root)
	if err != nil {
		return "", err
	}
	_, cfgErr = root.Stat(configName)
	_, manifestErr = root.Stat(manifestName)
	if errors.Is(cfgErr, fs.ErrNotExist) && errors.Is(manifestErr, fs.ErrNotExist) {
		return path, nil
	}
	if !match {
		return "", errors.New("所选目录缺少有效的" + profile.label + "游戏配置或清单")
	}
	return path, nil
}

func (p *panel) run(action string) { p.runWithSource(action, "") }

func (p *panel) runWithSource(action, source string) {
	if !p.canRunAction() {
		return
	}
	directory := p.directory
	if err := p.transferConflict(p.region, directory); err != nil {
		p.alertTitle, p.alertMessage = "目录正在使用", err.Error()
		p.publish()
		return
	}
	mode := p.launchMode
	switch action {
	case launchUpdateAction:
		mode, action = "confirmed-update", launchGameAction
	case protectedLaunchAction:
		mode, action = "protected", launchGameAction
	case directGame:
		mode, action = "direct", launchGameAction
	case steamGame:
		mode, action = "steam", launchGameAction
	case confirmPatchAction:
		if cached := p.regionCache[p.region]; cached != nil && cached.patchLaunchMode != "" {
			mode = cached.patchLaunchMode
		}
	}
	ctx, cancel := context.WithCancel(p.parent)
	p.outcome = actionNotice{}
	p.modified = false
	var transfer *gameTransfer
	if action == installGame || action == repairGame || action == updateGame {
		p.action, p.phase, p.speed, p.fraction = "", "", "", 0
		transfer = p.beginTransfer(action, cancel)
	} else {
		p.cancel = cancel
		p.status, p.phase, p.action, p.fraction, p.speed = action+"…", "", action, 0, ""
	}
	p.publish()
	profile, params := p.profile(), p.params
	settingsPath := p.settings
	// A paused install may share its region's login data with another copy.
	// Keep the requested cleanup distinct from a full uninstall even if the
	// on-disk marker changes before the worker opens the directory.
	workerAction := action
	if action == uninstallGame && p.pending == installGame {
		workerAction = discardDownload
	}
	settings := p.patchSettingsFor(p.region)
	report := p.beginReport(action)
	report.snap.Directory = directory
	var patch evidence.Patch
	if p.region.supportsPatch() && (isLocAction(action) || action == repairGame) {
		patch = evidence.NewPatch(string(p.region), settings.JPLocEnabledModules)
		if isLocAction(action) && p.lastRepair.region == p.region && p.lastRepair.dir == directory && time.Since(p.lastRepair.at) < 30*time.Minute {
			patch.Repair = p.lastRepair.result
		}
	}
	ctx, report.trace = p.reports.Begin(ctx, report.snap.Event.Op, string(profile.id), patch)
	checkMode := p.launchCheck
	rate := &downloadRate{limiter: &p.limiter}
	if transfer != nil {
		go p.watchTransfer(ctx, rate, transfer)
	}
	go func() {
		defer p.reports.Guard(report.trace, report.snap.Event.Op, string(profile.id))
		var mu sync.Mutex
		var last time.Time
		var phase string
		var displayed int
		progress := func(next string, done, total int) {
			mu.Lock()
			defer mu.Unlock()
			if next == phase {
				if done <= displayed || (done != total && time.Since(last) < 200*time.Millisecond) {
					return
				}
			}
			last, phase, displayed = time.Now(), next, done
			status := fmt.Sprintf("%s %d / %d", next, done, total)
			if action == uninstallGame {
				status = fmt.Sprintf("%s（%d%%）", next, (100*done+total/2)/total)
			}
			p.render(ctx, func() {
				fraction := float64(done) / float64(total)
				if transfer != nil {
					if p.transfers[profile.id] == transfer {
						transfer.status, transfer.phase, transfer.fraction = status, next, fraction
					}
				} else {
					p.status, p.phase, p.fraction = status, next, fraction
				}
			})
		}
		message, err := profile.runGameAction(ctx, params, directory, workerAction, checkMode, mode, p.dataDirectory, rate, progress, settings, source)
		if err == nil && action == uninstallGame {
			if err := os.Remove(settingsPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				message += "清除已保存的安装路径失败。"
			}
		}
		p.window.Update(func() {
			defer cancel()
			if p.window.IsDestroyed() {
				return
			}
			defer func() {
				if p.quitAfterActions && p.cancel == nil && len(p.transfers) == 0 {
					p.quitAfterActions = false
					mygo.App.Quit()
				}
			}()
			if transfer != nil && p.transfers[transfer.region] != transfer {
				return
			}
			var failure *d.Snapshot
			if ctx.Err() == nil || err != nil && !evidence.IsCanceled(err) {
				failure = report.finish(p, err, rate)
			} else {
				report.trace.Finish("cancelled", nil)
			}
			if transfer != nil && !p.finishTransfer(transfer, message, err) {
				if entry := p.regionCache[transfer.region]; entry != nil && failure != nil {
					entry.transferNotice.failure = failure
				}
				p.publish()
				return
			}
			p.cancel = nil
			p.speed = ""
			if err == nil && action == uninstallGame {
				p.directory = ""
			}
			p.refresh()
			// A cancel can arrive after the worker has posted its result.
			// A successful handoff, on the other hand, has already started the game.
			if startsGame(action) && err != nil && ctx.Err() != nil {
				err = ctx.Err()
			}
			errors.As(err, &p.launchDecision)
			var modified modifiedAssetsError
			p.modified = errors.As(err, &modified)
			if p.modified {
				p.regionCache[p.region].patchLaunchMode = mode
			}
			canceled := evidence.IsCanceled(err)
			switch {
			case canceled:
				p.status = ""
			case err != nil:
				p.status = actionFailureDetail(action, err)
			default:
				p.status = message
				if action == repairGame {
					p.alertTitle, p.alertMessage = repairGame+"结果", message
				}
				if action == locRestoreForUpdate {
					meta := patchMetaFor(p.region)
					p.launchDecision = &launchDecision{
						kind:     decisionRestoredReady,
						title:    meta.originalName + "已还原就绪",
						detail:   message,
						restored: true,
					}
				}
			}
			locChanged := isLocAction(action) || action == verifyGame || action == repairGame || action == updateGame || action == uninstallGame
			launchBlocked := err != nil && (action == launchGameAction || action == confirmPatchAction)
			if isLocAction(action) || launchBlocked || action == repairGame || action == launchGameAction || action == confirmPatchAction {
				p.locDiagnosticRegion, p.locDiagnosticDir, p.locDiagnostic = p.region, directory, p.status
				p.status = launchBarLine(p.status)
			}
			if (locChanged || launchBlocked) && (p.locPage || (p.locStatus.region == p.region && p.locStatus.dir != "")) {
				p.refreshLoc()
			}
			recordDetail := p.status
			p.actionOutcome(workerAction, err)
			if failure != nil && p.outcome.title != "" {
				p.outcome.failure = failure
			}
			p.saveLocalState()
			if canceled {
				recordDetail = "操作已取消。"
			}
			if err == nil && recordDetail == "" && (action == launchGameAction || action == confirmPatchAction) {
				recordDetail = "已启动游戏"
			}
			p.record(action, recordDetail)
			if err == nil && action == uninstallGame {
				p.preferLocalGame()
			}
			p.publish()
		})
	}()
}

const protectedLaunchAction = "保护启动"
const launchUpdateAction = "启动游戏以更新资源"
const remoteCheck = "remote"
const executableCheck = "executable"

func (profile regionProfile) runGameAction(ctx context.Context, params []string, directory, action, checkMode, mode, dataDir string, rate *downloadRate, progress func(string, int, int), settings locSettings, source string) (message string, resultErr error) {
	defer func() { resultErr = evidence.Capture(resultErr) }()
	evidence.Phase(ctx, "game", "directory")
	if !filepath.IsAbs(directory) {
		return "", errors.New("请先选择安装目录")
	}
	if profile.otherInstallTag(filepath.Base(filepath.Clean(directory))) {
		return "", errors.New("游戏目录名称与所选区服不匹配")
	}
	writeGame := action == installGame || action == repairGame || action == updateGame
	if !profile.id.valid() || profile.api == "" {
		return "", errors.New("无效的游戏区服")
	}
	if isLocAction(action) && !profile.id.allowsPatchAction(action) {
		return "", errors.New("当前区服不支持补丁")
	}
	if writeGame || action == launchGameAction || action == confirmPatchAction {
		evidence.Phase(ctx, "game", "running")
		if profile.gameRunning(directory) {
			return "", actionHint("星塔旅人正在运行，请先关闭游戏。")
		}
	}
	if steamGlobalPath(directory) {
		if action != launchGameAction {
			return "", actionHint("请在 Steam 中管理游戏。")
		}
		if !profile.inspectLocal(directory).steam {
			return "", actionHint("请在 Steam 中检查游戏安装。")
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		evidence.Phase(ctx, "game", "steam")
		return "", openSteamApp("steam://rungameid/" + steamGlobalID)
	}
	if action == installGame {
		if err := os.MkdirAll(directory, 0755); err != nil {
			return "", err
		}
	}
	evidence.Phase(ctx, "game", "directory")
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", evidence.Capture(err)
	}
	defer root.Close()
	if action == discardDownload {
		return profile.removeDownload(ctx, root, func() bool { return profile.gameRunning(directory) }, progress)
	}
	meta := patchMetaFor(profile.id)
	var manager *jploc.Manager
	if profile.id.supportsPatch() {
		manager = newPatchManager(dataDir, profile.id, settings)
	}
	if isLocAction(action) {
		if _, err := root.Stat(pendingName); !errors.Is(err, fs.ErrNotExist) {
			return "", actionHint("请先完成游戏维护")
		}
		if profile.id == regionTW {
			return runTWTextAction(ctx, dataDir, directory, action, source, rate, progress)
		}
		return runLocAction(ctx, manager, profile.id, settings, directory, action, source, rate, progress)
	}
	if profile.id == regionTW && (writeGame || action == uninstallGame) {
		if _, err := jploc.GuardTWText(ctx, dataDir, directory, true); err != nil {
			return "", err
		}
	}
	var repairPrep *jploc.RepairPrepResult
	prepareMaintenance := func() error {
		var err error
		evidence.Mark(ctx, "repair_pre", "repair_failed")
		repairPrep, err = preparePatchRepair(ctx, manager, profile.id, directory, progress)
		evidence.Change(ctx, func(p *evidence.Patch) {
			if err != nil {
				p.Before = "fail"
				p.Repair = "fail"
				return
			}
			p.Before = "pass"
			p.Stage = "repair_base"
			p.Reason = "repair_failed"
			if repairPrep != nil {
				p.Count(-1, 1, repairPrep.PendingOfficialRepair)
				if repairPrep.PendingOfficialRepair > 0 || repairPrep.CatalogUnavailable {
					p.Before = "partial"
				}
			}
		})
		return err
	}
	defer func() {
		if repairPrep == nil {
			return
		}
		if !repairPrep.RestoredBeforeRepair {
			return
		}
		if resultErr == nil {
			message += fmt.Sprintf("\n已在维护前自动还原本地备份的%s文件；完成后可随时前往「%s」一键%s。", meta.noun, meta.pageTitle, meta.restoreVerb)
		} else {
			resultErr = fmt.Errorf("已先安全还原本地备份的%s文件。%w", meta.originalName, resultErr)
		}
	}()
	if action == uninstallGame {
		message, err := profile.uninstall(ctx, root, func() bool { return profile.gameRunning(directory) }, progress)
		if err == nil {
			if manager != nil {
				if e := manager.ClearActiveStateForDir(directory); e != nil {
					return message, e
				}
			}
			if err := profile.clearGameSettings(); err != nil {
				message += "清理本机游戏设置失败。"
			}
		}
		return message, err
	}
	if writeGame {
		targetErr := profile.verifyInstallTarget(root)
		if targetErr != nil && (!errors.Is(targetErr, errInstallResidue) || action != installGame || !strings.EqualFold(filepath.Base(directory), profile.tag)) {
			return "", targetErr
		}
		evidence.Phase(ctx, "game", "manifest")
		release, err := profile.latestRelease(ctx)
		if err != nil {
			return "", fmt.Errorf("读取%s版本失败：%w", profile.label, err)
		}
		if profile.id == regionBili {
			if current, e := jploc.BiliVersion(root); e == nil && newerVersion(current, release.Version) {
				return "", actionHint("B服本地版本较新，请稍后再试。")
			}
		}
		evidence.Note(ctx, evidence.Step{Detail: evidence.Public(release.Version, "", "").Game, Metrics: map[string]int64{"files": int64(len(release.Files))}})
		files := release.Files
		if targetErr != nil {
			if err := verifyInstallResidue(root, files); err != nil {
				return "", err
			}
		}
		if action == updateGame {
			previous, err := profile.localManifest(root)
			if marker, markerErr := root.ReadFile(pendingName); err != nil && markerErr == nil && string(marker) == updateGame {
				previous, err = profile.savedManifest(root)
			}
			if err != nil {
				return "", fmt.Errorf("读取更新前的游戏清单失败：%w", err)
			}
			if !newerVersion(release.Version, previous.Version) {
				marker, err := root.ReadFile(pendingName)
				if err != nil || string(marker) != updateGame || release.Version != previous.Version {
					return "当前已是最新版本。", nil
				}
			}
			files, err = profile.updateFiles(ctx, root, previous, release.manifest)
			if err != nil {
				return "", err
			}
		}
		if manager != nil && (action == updateGame || action == repairGame) {
			if err := prepareMaintenance(); err != nil {
				return "", err
			}
		}
		if err := root.WriteFile(pendingName, []byte(action), 0600); err != nil {
			return "", err
		}
		if action == installGame {
			// Keep the exact package list for offline removal, separate from
			// the official metadata which denotes a completed installation.
			if err := release.manifest.save(root, downloadManifest); err != nil {
				return "", err
			}
		}
		stats, err := release.installWithStats(ctx, root, files, rate, progress)
		if err != nil {
			return "", err
		}
		if manager != nil && (action == repairGame || action == updateGame) {
			evidence.Change(ctx, func(p *evidence.Patch) {
				p.Stage = "repair_post"
				p.Reason = "repair_failed"
				p.Repair = "fail"
				p.After = "fail"
				p.Count(-1, 0, stats.CheckedFiles)
				p.Count(-1, 3, stats.DownloadedFiles)
			})
			if err := manager.FinishRepair(directory); err != nil {
				return "", err
			}
		}
		if err := root.Remove(pendingName); err != nil {
			return "", err
		}
		if action == installGame {
			if cleanup := root.Remove(downloadManifest); cleanup != nil && !os.IsNotExist(cleanup) {
				evidence.Note(ctx, evidence.Step{Phase: "cleanup", Level: "WARN", Result: "failed", Detail: cleanup.Error()})
			}
		}
		summary := fmt.Sprintf("%s完成：基础包共校验 %d 个文件，下载修复 %d 个（%s）。", action, stats.CheckedFiles, stats.DownloadedFiles, formatBytes(stats.DownloadedBytes))
		if action == repairGame && manager != nil {
			evidence.Change(ctx, func(p *evidence.Patch) {
				p.Stage = "hotfix"
				p.Reason = "hotfix_failed"
				p.Repair = "partial"
				p.After = "partial"
			})
			r, e := manager.RepairPersistentFromOfficialCDN(ctx, directory, jploc.RepairPersistentOptions{Progress: progress, RateLimit: func(ctx context.Context, n int) error { rate.bytes.Add(int64(n)); return rate.wait(ctx, n) }})
			if r != nil && (len(r.RepairedFiles) > 0 || len(r.DiffOnlyRemaining) > 0 || len(r.UnindexedRemaining) > 0) {
				summary += fmt.Sprintf("\n热更层直接修复 %d 个文件（%s）。", len(r.RepairedFiles), formatBytes(r.BytesDownloaded))
			}
			if e != nil {
				return "", partialRepair(summary, e)
			}
			evidence.Change(ctx, func(p *evidence.Patch) {
				p.Stage = "repair_post"
				p.Reason = "none"
				p.Repair = "pass"
				p.After = "pass"
				remaining := len(r.DiffOnlyRemaining) + len(r.UnindexedRemaining)
				p.Count(-1, 1, remaining)
				p.Count(-1, 3, len(r.RepairedFiles))
				if remaining > 0 || repairPrep != nil && repairPrep.CatalogUnavailable {
					p.After = "partial"
					p.Repair = "partial"
					p.Reason = "no_backup"
				}
			})
			if repairPrep != nil && repairPrep.CatalogUnavailable {
				summary += fmt.Sprintf("\n暂未拉取到云端%s清单，热更校验仅覆盖已登记文件。", meta.noun)
			}
			if n := len(r.DiffOnlyRemaining) + len(r.UnindexedRemaining); n > 0 {
				summary += fmt.Sprintf("\n另有 %d 个差分热更文件缺少本地备份，可在「%s」导入旧备份还原，或启动游戏在游戏内自动完成更新。", n, meta.pageTitle)
			}
		}
		return summary, nil
	}
	if _, err := root.Stat(pendingName); !errors.Is(err, fs.ErrNotExist) {
		return "", actionHint("请先完成安装或修复")
	}
	evidence.Phase(ctx, "game", "manifest")
	m, err := profile.localManifest(root)
	if err != nil {
		return "", fmt.Errorf("读取本地清单失败，请先修复游戏：%w", err)
	}
	if action == steamRegister {
		if info, err := root.Stat(profile.executable); err != nil || !info.Mode().IsRegular() {
			return "", actionHint("找不到游戏启动程序，请先修复游戏")
		}
		evidence.Phase(ctx, "game", "steam")
		return profile.steamAction(ctx, dataDir, directory, params, true, progress)
	}
	if action == shortcutGame {
		path, err := profile.desktopShortcut(directory)
		if err != nil {
			return "", fmt.Errorf("创建快捷方式失败：%w", err)
		}
		return "已保存 " + filepath.Base(path), nil
	}
	if mode == "confirmed-update" && profile.id != regionTW {
		checkMode = executableCheck
	}
	evidence.Note(ctx, evidence.Step{Detail: evidence.Public(m.Version, "", "").Game})
	evidence.Phase(ctx, "game", "guard")
	warning, err := protectLocLaunch(ctx, manager, profile.id, (mode == "protected" || settings.JPLocProtectedLaunch) && mode != "confirmed-update" && action != verifyGame, directory)
	if err != nil {
		return "", err
	}
	if (action != verifyGame && checkMode == remoteCheck) || (action == verifyGame && profile.id == regionBili && len(m.Files) == 0) {
		m, _, err = profile.officialManifest(ctx, m.Version, m.Basis)
		if err != nil {
			return "", fmt.Errorf("无法加载当前版本的官方清单，可在设置中切换为本地清单：%w", err)
		}
	}
	if action == verifyGame {
		evidence.Phase(ctx, "game", "verify")
		damaged, err := findDamaged(ctx, root, m.Files, true, func(done, total int) {
			progress("正在校验游戏", done, total)
		})
		if err != nil {
			return "", err
		}
		var s jploc.InstallStatus
		if manager != nil {
			s, err = manager.InspectCatalog(ctx, directory)
			if err != nil {
				return "", err
			}
		}
		if profile.id == regionTW {
			return reportTWVerification(ctx, dataDir, directory, m.Files, damaged)
		}
		return reportVerification(profile.id, m.Files, damaged, s)
	}
	var inspect func(string) (jploc.InstallStatus, error)
	if manager != nil {
		inspect = manager.Inspect
	} else if profile.id == regionTW {
		inspect = twLaunchInspector(ctx, dataDir)
	}
	evidence.Phase(ctx, "game", "verify")
	if err := profile.verifyLaunchManifest(ctx, root, m, checkMode, directory, action == confirmPatchAction, inspect, func(done, total int) {
		progress("正在校验游戏", done, total)
	}); err != nil {
		return "", err
	}
	if profile.id == regionTW {
		// All launch modes, including a new click after restoration, must
		// check the actual current installation before process handoff.
		evidence.Phase(ctx, "game", "guard")
		warning, err = protectTWLaunch(ctx, dataDir, directory)
		if err != nil {
			return "", err
		}
		if profile.gameRunning(directory) {
			return "", actionHint("星塔旅人正在运行，请先关闭游戏。")
		}
	}
	if warning != "" {
		defer func() {
			if resultErr == nil {
				message = strings.TrimSpace(message + " " + warning)
			}
		}()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if mode == "steam" && !LaunchedBySteam() {
		evidence.Phase(ctx, "game", "steam")
		return profile.steamAction(ctx, dataDir, directory, params, false, progress)
	}
	evidence.Phase(ctx, "game", "process")
	if err := profile.launchGame(ctx, directory, params); err != nil {
		return "", fmt.Errorf("无法启动游戏：%w", err)
	}
	return "", nil
}

func (profile regionProfile) verifyLaunchManifest(
	ctx context.Context,
	root *os.Root,
	m manifest,
	checkMode, directory string,
	confirmed bool,
	inspect func(string) (jploc.InstallStatus, error),
	progress func(int, int),
) error {
	if profile.id == regionBili {
		version, err := jploc.BiliVersion(root)
		if err != nil || version != m.Version || m.Name != profile.tag {
			return actionHint("B服游戏目录或版本已变化，请重新选择游戏目录")
		}
	}
	if progress == nil {
		progress = func(int, int) {}
	}
	files := m.Files
	if checkMode == executableCheck {
		files = nil
	}
	damaged, err := findDamaged(ctx, root, files, false, progress)
	if err != nil {
		return err
	}
	for _, f := range m.Files {
		if strings.EqualFold(f.name(), profile.executable) {
			ok, err := checkFile(ctx, root, f, true)
			if err != nil || !ok {
				return errors.New(profile.executable + " 校验失败，请修复游戏")
			}
			break
		}
	}
	if len(damaged) > 0 && inspect != nil && (profile.id.supportsPatch() || profile.id == regionTW) {
		status, err := inspect(directory)
		if err != nil {
			return err
		}
		damaged = excludeLocalized(damaged, status)
	}
	if err := profile.checkModifiedAssets(root, damaged, confirmed); err != nil {
		return err
	}
	return ctx.Err()
}

func (p *panel) watchTransfer(ctx context.Context, rate *downloadRate, t *gameTransfer) {
	const interval = 500 * time.Millisecond
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var previous int64
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			total := rate.bytes.Load()
			n := total - previous
			previous = total
			p.render(ctx, func() {
				if p.transfers[t.region] == t && (t.phase == "正在下载并校验文件" || t.phase == "正在修复热更资源") {
					t.speed = fmt.Sprintf(" · %.1f MiB/s", float64(n)/mebibyte/interval.Seconds())
				}
			})
		}
	}
}

type modifiedAssetsError int

func (e modifiedAssetsError) Error() string {
	return fmt.Sprintf("有 %d 个游戏资源与官方清单不同。如果已安装补丁，可以保留补丁并启动。", int(e))
}

func (profile regionProfile) checkModifiedAssets(root *os.Root, damaged []gameFile, confirmed bool) error {
	if len(damaged) > 0 && !profile.id.supportsPatch() {
		return actionHint(fmt.Sprintf("有 %d 个游戏文件与官方清单不符，请先修复游戏", len(damaged)))
	}
	for _, file := range damaged {
		if strings.HasPrefix(strings.ToLower(file.name()), profile.dataPrefix+"/streamingassets/") {
			info, err := root.Stat(filepath.FromSlash(file.name()))
			if err == nil && info.Mode().IsRegular() {
				continue
			}
		}
		return actionHint(fmt.Sprintf("有 %d 个游戏文件缺失或异常，请检查安装目录", len(damaged)))
	}
	if len(damaged) > 0 && !confirmed {
		return modifiedAssetsError(len(damaged))
	}
	return nil
}

func (profile regionProfile) matchingInstallMetadata(root *os.Root) (bool, error) {
	if profile.id == regionBili {
		if _, err := root.Lstat(configName); !errors.Is(err, fs.ErrNotExist) {
			return false, errors.New("B服目录中存在其他区服配置")
		}
		if _, err := profile.readManifest(root, downloadManifest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		if _, err := profile.savedManifest(root); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		if jploc.IsBiliApp(root) {
			return true, nil
		}
		if _, err := root.Lstat("xtlr_Data/app.info"); !errors.Is(err, fs.ErrNotExist) {
			return false, errors.New("游戏渠道与 B服不符")
		}
		return false, nil
	}
	if jploc.IsBiliApp(root) {
		return false, errors.New("所选目录属于 B服，请切换区服")
	}
	// A paused first install can have only a download manifest. Never
	// replace it with another region's package, even after a folder rename.
	if _, err := profile.readManifest(root, downloadManifest); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("下载清单无效或区服不符，已保留下载进度：%w", err)
	}
	match := false
	if data, err := root.ReadFile(configName); err == nil {
		var config gameConfig
		if json.Unmarshal(data, &config) == nil {
			if config.Tag != profile.tag || config.Name != profile.gameName {
				return false, errors.New("游戏配置与所选区服不匹配，请选择" + profile.label + "游戏目录")
			}
			match = true
		}
	}
	if data, err := root.ReadFile(manifestName); err == nil {
		var m manifest
		err := json.Unmarshal(data, &m)
		if profile.otherInstallTag(m.Name) || (!match && m.Name != "" && m.Name != profile.tag) {
			return false, errors.New("游戏清单与所选区服不匹配，请选择" + profile.label + "游戏目录")
		}
		match = match || (err == nil && m.validate(profile) == nil)
	}
	return match, nil
}

var errInstallResidue = errors.New("请选择空目录或已有的星塔旅人安装目录")

func (profile regionProfile) verifyInstallTarget(root *os.Root) error {
	if match, err := profile.matchingInstallMetadata(root); match || err != nil {
		return err
	}
	if info, err := root.Stat(pendingName); err == nil && info.Mode().IsRegular() && strings.EqualFold(filepath.Base(root.Name()), profile.tag) {
		return nil
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	if _, err := dir.Readdirnames(1); errors.Is(err, io.EOF) {
		return nil
	}
	return errInstallResidue
}

// An official uninstall leaves files outside the manifest in place.
func verifyInstallResidue(root *os.Root, files []gameFile) error {
	for _, name := range []string{configName, manifestName, pendingName} {
		if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("安装目录中已有文件或无法访问：%s", name)
		}
	}
	for _, f := range files {
		name := filepath.FromSlash(f.name())
		if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("安装目录中已有文件或无法访问：%s", name)
		}
	}
	return nil
}
