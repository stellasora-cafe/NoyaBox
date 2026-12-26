// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"reflect"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/jploc"
	"github.com/stellasora-cafe/noyabox/tracker"
)

// The controller owns the mutable business model. Each UI subtree subscribes
// only to the snapshot it displays. Loaded slices are replaced as a whole.
type launchState struct {
	region                                      launcherRegion
	directory, version, latest, pending, action string
	installed, modified, busy                   bool
}
type settingsState struct {
	launch                                     launchState
	folder, checking, toolboxChecking, waiting bool
	game, toolbox, url, mode, check            string
	limit                                      int
}
type patchState struct {
	region                                       launcherRegion
	directory, pending, diagnostic, networkError string
	locked, loading, probing                     bool
	settings                                     locSettings
	snapshot                                     locSnapshot
	network                                      jploc.BestCFStatus
}
type newsState struct {
	region  launcherRegion
	banners []eventBanner
	groups  []announcementGroup
}
type navigation struct {
	tab          int
	patch, ready bool
}
type accountDialog struct {
	action, account string
	confirm         bool
}
type engineState struct {
	busy, probing                bool
	pid                          int
	status, folder, source, host string
	processes                    []tracker.Process
	app                          tracker.AppState
}
type filters struct {
	roster, affinity string
	favorites        bool
	character        int
}
type viewSignals struct {
	scanning                                           *ui.Signal[bool]
	receipt                                            *ui.Signal[launchReceipt]
	outcome                                            *ui.Signal[actionNotice]
	speed                                              *ui.Signal[string]
	appearance                                         *ui.Signal[launcherAppearance]
	games                                              *ui.Signal[gameOverview]
	dark                                               *ui.Signal[bool]
	titleHover                                         *ui.Animated
	maximized                                          *ui.Signal[bool]
	regions                                            *ui.Signal[bool]
	settingsTab, downloadTab                           *ui.Signal[int]
	download                                           *ui.Signal[downloadDraft]
	region                                             *ui.Signal[launcherRegion]
	locked, tools, diagnostics, settings, confirm, log *ui.Signal[bool]
	decision                                           *ui.Signal[*launchDecision]
	alert                                              *ui.Signal[[2]string]
	wallpaper                                          *ui.Signal[*ui.Bitmap]
	slide                                              *ui.Signal[bannerCarousel]
	news                                               *ui.Signal[newsState]
	launch                                             *ui.Signal[launchState]
	options                                            *ui.Signal[settingsState]
	fraction                                           *ui.Signal[float64]
	status, phase, diagnostic                          *ui.Signal[string]
	patch                                              *ui.Signal[patchState]
	nav                                                *ui.Signal[navigation]
	engine                                             *ui.Signal[engineState]
	task                                               *ui.Signal[tracker.Task]
	dialog                                             *ui.Signal[accountDialog]
	filters                                            *ui.Signal[filters]
	newsTab, mode, portraits, covers, network          *ui.Signal[int]
	records                                            *ui.Signal[tracker.RecordsQueryResult]
	home                                               *ui.Signal[tracker.HomeSummary]
	roster                                             *ui.Signal[tracker.RosterData]
	affinity                                           *ui.Signal[tracker.AffinityData]
	calendar                                           *ui.Signal[tracker.CalendarData]
}

func bind[T comparable](field **ui.Signal[T], value T) {
	if *field == nil {
		*field = ui.NewSignal(value)
	} else {
		(*field).Set(value)
	}
}
func bindSnapshot[T any](field **ui.Signal[T], value T) {
	if *field == nil {
		*field = ui.NewSignalFunc(value, func(a, b T) bool { return reflect.DeepEqual(a, b) })
	} else {
		(*field).Set(value)
	}
}

func (p *panel) bindView() {
	v := &viewSignals{portraits: ui.NewSignal(0), covers: ui.NewSignal(0), network: ui.NewSignal(0)}
	p.signals = v
	p.publish()
	p.watchFeedback(v)
	// Keep the glass at its current blur while the theme button rebuilds the bar.
	v.titleHover = ui.NewAnimated(0, ui.Animation{Duration: titleLeaveMotion, Ease: easeOutCubic})
	v.settingsTab = ui.NewSignal(0)
	v.downloadTab = ui.NewSignal(0)
	v.download = ui.NewSignal(p.initialDownload())
	ui.OnCleanup(func() {
		if p.signals == v {
			p.signals = nil
		}
	})
}

func (p *panel) publish() {
	v := p.signals
	if v == nil {
		return
	}
	bind(&v.region, p.region)
	bind(&v.scanning, p.scanning)
	bind(&v.receipt, p.receipt)
	bind(&v.outcome, p.outcome)
	bind(&v.speed, p.speed)
	bind(&v.dark, p.appearance.Dark)
	bind(&v.maximized, p.maximized)
	bind(&v.regions, p.regionsOpen)
	bind(&v.appearance, p.appearance)
	bind(&v.games, p.games())
	bind(&v.locked, !p.canSwitchRegion())

	bind(&v.settings, p.settingsOpen)

	bind(&v.wallpaper, p.background)
	bind(&v.slide, p.carousel)
	bindSnapshot(&v.news, newsState{p.region, p.banners, p.news})
	bind(&v.newsTab, p.newsAt)
	launch := launchState{p.region, p.directory, p.version, p.latest, p.pending, p.action, p.installed, p.modified, p.cancel != nil}
	bind(&v.launch, launch)
	bind(&v.options, settingsState{launch, p.folderExists, p.checking, p.toolboxChecking, p.launchRequested, p.gameUpdate, p.toolboxUpdate, p.releaseURL, p.launchMode, p.launchCheck, p.rateLimit})
	bind(&v.fraction, p.fraction)
	bind(&v.phase, launchBarLine(p.phase))
	bind(&v.status, launchBarLine(p.status+p.speed))
	if p.diagnostics {
		bind(&v.diagnostic, p.diagnosticText())
	}
	if p.locPage {
		bindSnapshot(&v.patch, patchState{p.region, p.directory, p.pending, p.locDiagnostic, p.locBestCFErr, !p.canSwitchRegion(), p.locLoading, p.locBestCFLoading, p.patchSettingsFor(p.region), p.locStatus, p.locBestCF})
	}
	bind(&v.tools, p.tools)
	bind(&v.diagnostics, p.diagnostics)
	bind(&v.decision, p.launchDecision)
	bind(&v.alert, [2]string{p.alertTitle, p.alertMessage})
	bind(&v.confirm, p.confirmingWrite)
	s := p.tracker
	if s == nil {
		bind(&v.nav, navigation{patch: p.locPage})
		return
	}
	bind(&v.nav, navigation{s.tab, p.locPage, s.ready})
	bind(&v.log, s.logOpen)
	bind(&v.dialog, accountDialog{s.modal, s.account, s.confirm})
	bindSnapshot(&v.task, s.task)
	bindSnapshot(&v.engine, engineState{s.busy, s.probingBestCF, s.pid, s.status, s.folder, s.source, s.bestCFHost, s.processes, s.app})
	bind(&v.filters, filters{s.rosterSearch, s.affinitySearch, s.favorites, s.character})
	bind(&v.mode, s.mode)
	bindSnapshot(&v.records, s.records)
	bindSnapshot(&v.home, s.home)
	bindSnapshot(&v.roster, s.roster)
	bindSnapshot(&v.affinity, s.affinity)
	bindSnapshot(&v.calendar, s.calendar)
}
