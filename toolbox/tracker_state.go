// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/ss-cafe-tool/tracker"
)

// Each session owns its engine until Close has reaped the child process.
type trackerSession struct {
	context.Context
	cancel            context.CancelFunc
	done              chan struct{}
	refreshing, dirty bool // Accessed on the UI thread.
}

type trackerController struct {
	p                                    *panel
	directory, output, source, assetsDir string
	portraits                            *portraitCache
	session                              *trackerSession
	client                               *tracker.Client
	closing, busy, ready, logOpen        bool
	status                               string
	task                                 tracker.Task
	app                                  tracker.AppState
	home                                 tracker.HomeSummary
	records                              tracker.RecordsQueryResult
	roster                               tracker.RosterData
	affinity                             tracker.AffinityData
	calendar                             tracker.CalendarData
	processes                            []tracker.Process
	pid, tab, mode, character            int
	query                                tracker.RecordsQueryParams
	readID                               uint64
	rosterSearch, affinitySearch         string
	favorites                            bool
	images                               map[string]ui.ImageSource
	editUID, folder                      string
	modal, account, name, newUID, target string
	confirm                              bool
}

func newTracker(p *panel, directory string) *trackerController {
	s := &trackerController{
		p: p, directory: directory, output: filepath.Join(directory, "tracker"),
		query:  tracker.RecordsQueryParams{Mode: tracker.RecordsFive, Page: 1, PageSize: 30, Category: "all"},
		images: make(map[string]ui.ImageSource),
	}
	appRoot := trackerAppRoot(directory)
	s.usePortraits(tracker.ResolveAssetsDir(tracker.ResolveOptions{AppRoot: appRoot, ExeDir: appRoot, DataDir: directory, OutputDir: s.output}))
	return s
}

func trackerAppRoot(directory string) string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return directory
}

// usePortraits reads portraits from the engine's cache and the bundled assets,
// repainting the window as they finish decoding.
func (s *trackerController) usePortraits(assetsDir string) {
	if s.portraits != nil && s.assetsDir == assetsDir {
		return
	}
	s.assetsDir = assetsDir
	var cache *portraitCache
	cache = newPortraitCache(s.output, assetsDir, func() {
		window := s.p.window
		if window == nil {
			cache.repainted()
			return
		}
		mygo.RunOnMain(func() {
			cache.repainted()
			if !window.IsDestroyed() {
				window.Invalidate()
			}
		})
	})
	s.portraits = cache
}

func (s *trackerController) stopBeforeClose() bool {
	if s.session == nil {
		return false
	}
	if !s.closing {
		s.closing = true
		session := s.session
		session.cancel()
		go func() {
			<-session.done
			mygo.RunOnMain(func() {
				s.session = nil
				if !s.p.window.IsDestroyed() {
					s.p.window.Close()
				}
			})
		}()
	}
	return true
}

func (s *trackerController) start() {
	if s.closing {
		return
	}
	previous := s.session
	if previous != nil {
		previous.cancel()
	}
	ctx, cancel := context.WithCancel(s.p.parent)
	session := &trackerSession{Context: ctx, cancel: cancel, done: make(chan struct{})}
	s.session, s.client, s.ready, s.busy = session, nil, false, true
	s.images = make(map[string]ui.ImageSource)
	s.task = tracker.Task{}
	s.status = "正在启动招募档案引擎…"
	go func() {
		defer close(session.done)
		if previous != nil {
			<-previous.done
		}
		if ctx.Err() != nil {
			return
		}
		appRoot := trackerAppRoot(s.directory)
		err := os.MkdirAll(s.output, 0755)
		var spec tracker.LaunchSpec
		var client *tracker.Client
		if err == nil {
			spec, err = tracker.ResolveEngine(tracker.ResolveOptions{AppRoot: appRoot, ExeDir: appRoot, DataDir: s.directory, OutputDir: s.output})
		}
		if err == nil {
			client, err = tracker.Start(ctx, spec, func(e tracker.Event) { s.event(session, e) })
		}
		if client != nil {
			defer func() {
				shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				client.Close(shutdown)
			}()
		}
		var app tracker.AppState
		var processes []tracker.Process
		startup, finishStartup := context.WithTimeout(ctx, 20*time.Second)
		if err == nil {
			app, err = client.AppState(startup)
		}
		var processErr error
		if err == nil {
			processes, processErr = client.ProcessesList(startup)
		}
		finishStartup()
		s.p.render(ctx, func() {
			s.busy = false
			if err != nil {
				s.status = err.Error()
				return
			}
			s.applyApp(app)
			s.client, s.ready, s.source = client, true, spec.Source
			if spec.AssetsDir != "" {
				s.usePortraits(spec.AssetsDir)
			}
			s.setProcesses(processes)
			s.status = "引擎已连接"
			if processErr != nil {
				s.status = processErr.Error()
			}
			s.reload()
		})
		if err != nil {
			return
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !client.Alive() {
					s.p.render(ctx, func() {
						s.client = nil
						s.ready = false
						s.busy = false
						s.status = "引擎连接已断开"
					})
					return
				}
			}
		}
	}()
}

func (s *trackerController) event(session *trackerSession, e tracker.Event) {
	switch e.Name {
	case "changed":
		s.p.render(session.Context, s.refreshChanged)
	case "task":
		var task tracker.Task
		if json.Unmarshal(e.Payload, &task) == nil {
			s.p.render(session.Context, func() { s.task = task })
		}
	case "calendar":
		var data tracker.CalendarData
		if json.Unmarshal(e.Payload, &data) == nil {
			s.p.render(session.Context, func() {
				s.calendar = data
				s.loadImages(data.Items)
			})
		}
	}
}

// Coalesce archive notifications and operation completion, including changes
// received while an earlier snapshot or active page is being loaded.
func (s *trackerController) refreshChanged() {
	if s.client == nil {
		return
	}
	session, client := s.session, s.client
	s.portraits.forgetMissing()
	session.dirty = true
	if session.refreshing {
		return
	}
	session.refreshing = true
	time.AfterFunc(50*time.Millisecond, func() {
		s.p.render(session.Context, func() {
			session.dirty = false
			go func() {
				app, err := client.AppState(session.Context)
				var home tracker.HomeSummary
				var homeErr error
				if err == nil {
					home, homeErr = client.HomeSummary(session.Context)
				}
				s.p.render(session.Context, func() {
					finish := func() {
						session.refreshing = false
						if session.dirty {
							s.refreshChanged()
						}
					}
					if err != nil {
						s.status = err.Error()
						finish()
						return
					}
					s.applyApp(app)
					if homeErr == nil {
						s.home = home
					} else {
						s.status = homeErr.Error()
					}
					if s.tab != 0 {
						s.reloadPage(finish)
					} else {
						s.readID++ // Discard any older home request.
						finish()
					}
				})
			}()
		})
	})
}

func activeUID(app tracker.AppState) string {
	for _, account := range app.Accounts {
		if account.Key == app.ActiveAccount && account.UID != "" {
			return account.UID
		}
	}
	return app.Summary.UID
}

func (s *trackerController) applyApp(a tracker.AppState) {
	if !s.ready || s.app.ActiveAccount != a.ActiveAccount || activeUID(s.app) != activeUID(a) {
		s.roster = tracker.RosterData{}
		s.affinity = tracker.AffinityData{}
		s.home = tracker.HomeSummary{}
		s.records = tracker.RecordsQueryResult{}
		s.editUID = activeUID(a)
		s.character = 0
		s.query.Page = 1
		s.folder = ""
	}
	s.app = a
}

func (s *trackerController) setProcesses(items []tracker.Process) {
	s.processes = items
	for _, p := range items {
		if p.PID == s.pid {
			return
		}
	}
	s.pid = 0
	if len(items) > 0 {
		s.pid = items[0].PID
	}
}

func (s *trackerController) loadImages(items []tracker.CalendarItem) {
	if s.session == nil {
		return
	}
	ctx := s.session.Context
	for _, item := range items {
		key := item.Cover
		if _, ok := s.images[key]; ok || key == "" {
			continue
		}
		s.images[key] = nil
		go func() {
			path, ok := tracker.ResolveAssetPath(s.output, key)
			if !ok {
				return
			}
			data, err := os.ReadFile(path)
			var img ui.ImageSource
			if err == nil {
				img, err = ui.DecodeImage(data)
			}
			s.p.render(ctx, func() {
				if err != nil {
					delete(s.images, key)
					return
				}
				s.images[key] = img
			})
		}()
	}
}

// reload snapshots the current page query so a late response cannot replace a newer page.
func (s *trackerController) reload() {
	s.reloadPage(nil)
}

func (s *trackerController) reloadPage(done func()) {
	s.readID++
	if s.client == nil || s.tab > 4 {
		if done != nil {
			done()
		}
		return
	}
	id, tab, q, client, ctx := s.readID, s.tab, s.query, s.client, s.session.Context
	go func() {
		var apply func()
		var err error
		switch tab {
		case 0:
			var data tracker.HomeSummary
			data, err = client.HomeSummary(ctx)
			apply = func() { s.home = data }
		case 1:
			var data tracker.RecordsQueryResult
			data, err = client.RecordsQuery(ctx, q)
			apply = func() {
				s.records = data
				s.query.Page = data.Page
			}
		case 2:
			var data tracker.RosterData
			data, err = client.RosterLoad(ctx)
			apply = func() { s.roster = data }
		case 3:
			var data tracker.AffinityData
			data, err = client.AffinityLoad(ctx)
			apply = func() { s.affinity = data }
		case 4:
			var data tracker.CalendarData
			data, err = client.CalendarGet(ctx)
			apply = func() {
				s.calendar = data
				s.loadImages(data.Items)
			}
		default:
			return
		}
		s.p.render(ctx, func() {
			if done != nil {
				defer done()
			}
			if s.readID != id {
				return
			}
			if err != nil {
				s.status = err.Error()
				return
			}
			apply()
		})
	}()
}

// runTracker serializes user operations and refreshes account-scoped data after completion.
func runTracker[T any](s *trackerController, label string, call func(context.Context) (T, error), apply func(T) string) {
	if s.client == nil || s.busy {
		return
	}
	s.busy = true
	s.status = label + "…"
	s.task = tracker.Task{}
	ctx := s.session.Context
	go func() {
		result, err := call(ctx)
		s.p.render(ctx, func() {
			s.busy = false
			s.status = label + "完成"
			if err != nil {
				s.status = err.Error()
			} else if apply != nil {
				s.status = apply(result)
			}
			s.refreshChanged()
		})
	}()
}

func (s *trackerController) switchAccount(key string) {
	client := s.client
	runTracker(s, "切换账号", func(ctx context.Context) (tracker.OKResult, error) { return client.AccountsSwitch(ctx, key) }, nil)
}

func (s *trackerController) refreshProcesses() {
	if s.client != nil {
		runTracker(s, "刷新进程", s.client.ProcessesList, func(items []tracker.Process) string {
			s.setProcesses(items)
			return fmt.Sprintf("找到 %d 个游戏进程", len(items))
		})
	}
}

func (s *trackerController) capture() {
	pid, client := s.pid, s.client
	runTracker(s, "抓取记录", func(ctx context.Context) (tracker.CaptureResult, error) { return client.RecordsCapture(ctx, pid) }, func(r tracker.CaptureResult) string {
		return strings.TrimSpace(fmt.Sprintf("已抓取 %d 抽  %s", r.Pulls, strings.Join(r.Warnings, " · ")))
	})
}
