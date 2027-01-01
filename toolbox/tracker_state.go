// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

// Each session owns its engine until its shutdown completes.
type trackerSession struct {
	context.Context
	cancel            context.CancelFunc
	done              chan struct{}
	refreshing, dirty bool // Accessed on the UI thread.
}

// The same cover can leave the calendar and return before its old read ends.
// Each pending read owns its slot only while its request is current.
type coverRequest struct{ key string }

type trackerController struct {
	campLabel                            string
	p                                    *panel
	output, source                       string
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
	pendingCovers                        map[string]*coverRequest
	editUID, folder                      string
	modal, account, name, newUID, target string
	confirm                              bool
}

func newTracker(p *panel, directory string) *trackerController {
	s := &trackerController{
		p: p, output: filepath.Join(directory, "tracker"),
		query:  tracker.RecordsQueryParams{Mode: tracker.RecordsFive, Analyze: true, Page: 1, PageSize: 8, Category: "all"},
		images: make(map[string]ui.ImageSource),
	}
	var cache *portraitCache
	cache = newPortraitCache(s.output, func() {
		window := s.p.window
		if window == nil {
			cache.repainted()
			return
		}
		window.Update(func() {
			cache.repainted()
			if !window.IsDestroyed() && p.signals != nil {
				p.signals.portraits.Update(func(n int) int { return n + 1 })
			}
		})
	})
	s.portraits = cache
	return s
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
					if s.p.restarting {
						s.p.relaunchUpdated()
					} else {
						s.p.window.Close()
					}
				}
			})
		}()
	}
	return true
}

func (s *trackerController) start() {
	defer s.p.publish()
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
	s.pendingCovers = nil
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
		options := tracker.Options{OutputDir: s.output, Offline: s.campLabel != ""}
		client, err := tracker.Start(ctx, options, func(e tracker.Event) { s.event(session, e) })
		if client != nil {
			defer client.Close(context.Background())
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
			s.client, s.ready, s.source = client, true, "Go 原生"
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
		select {
		case <-ctx.Done():
		case <-client.Done():
			s.p.render(ctx, func() {
				s.client = nil
				s.ready = false
				s.busy = false
				s.status = "引擎已关闭"
			})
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
	if !s.ready || s.app.Server != a.Server || s.app.ActiveAccount != a.ActiveAccount || activeUID(s.app) != activeUID(a) {
		if s.modal == "分享卡" {
			s.modal = ""
		}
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
	// Only the current calendar can draw these covers. Keep shared keys
	// (including pending loads) when an update replaces part of the list.
	active := make(map[string]bool, len(items))
	for _, item := range items {
		active[item.Cover] = true
	}
	for key := range s.images {
		if !active[key] {
			delete(s.images, key)
			delete(s.pendingCovers, key)
		}
	}
	if s.session == nil {
		return
	}
	ctx := s.session.Context
	for _, item := range items {
		req := s.beginCover(item.Cover)
		if req == nil {
			continue
		}
		go func() {
			var img ui.ImageSource
			if path, ok := tracker.ResolveAssetPath(s.output, req.key); ok {
				if data, err := os.ReadFile(path); err == nil {
					img, _ = decodeTrackerImage(data)
				}
			}
			s.p.render(ctx, func() { s.finishCover(req, img) })
		}()
	}
}

func (s *trackerController) beginCover(key string) *coverRequest {
	if _, ok := s.images[key]; ok || key == "" {
		return nil
	}
	if s.pendingCovers == nil {
		s.pendingCovers = make(map[string]*coverRequest)
	}
	req := &coverRequest{key}
	s.pendingCovers[key] = req
	s.images[key] = nil
	return req
}

func (s *trackerController) finishCover(req *coverRequest, img ui.ImageSource) {
	if s.pendingCovers[req.key] != req {
		return
	}
	delete(s.pendingCovers, req.key)
	if img == nil {
		delete(s.images, req.key)
		return
	}
	s.images[req.key] = img
	if v := s.p.signals; v != nil {
		v.covers.Update(func(n int) int { return n + 1 })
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
	s.p.publish()
	op := s.p.beginReport("")
	op.snap.Event.Op = "sync"
	ctx, t := s.p.reports.Begin(s.session.Context, "sync", op.snap.Event.Region, evidence.Patch{})
	op.trace = t
	phase := "tracker"
	switch label {
	case "导出记录", "生成分享文件", "备份归档":
		phase = "export"
	case "导入记录":
		phase = "import"
	case "抓取记录":
		phase = "capture"
	}
	evidence.Phase(ctx, "tracker", phase)
	evidence.Note(ctx, evidence.Step{Detail: label})
	go func() {
		defer s.p.reports.Guard(t, "sync", op.snap.Event.Region)
		result, err := call(ctx)
		err = evidence.Capture(err)
		s.p.render(ctx, func() {
			s.busy = false
			s.status = label + "完成"
			op.finish(s.p, err, nil)
			if err != nil {
				s.status = evidence.Clean(err.Error())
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
