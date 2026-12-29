package camp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/stellasora-cafe/noyabox/tracker"
)

type Card struct {
	Summary
	Pulls, Travelers, Legacy int
	Level                    int
	Synced                   time.Time
	ProfileAt, AffinityAt    int64
	Pending                  bool
	WaitingHistory           bool // A live game session hasn't loaded its history, regardless of cloud totals.
	Mirror                   string
}
type Candidate struct {
	Region, UID, Nickname string
	Level                 int
	Skipped               bool
}

func (c Candidate) Key() string { return c.Region + "/" + c.UID }

type State struct {
	MismatchRegion, MismatchUID        string
	OwnerID, Username, Status, Problem string
	Authorizing, Busy                  bool
	Cards                              []Card
	Discoveries                        []Candidate
}
type Command struct {
	Action    string
	OwnerID   string
	Candidate Candidate
	Target    Summary
}
type Options struct {
	Directory string
	Browser   func(string) error
	Region    func(tracker.Process) string
	Changed   func(State)
	// Only the user's explicit connect action may start browser authorization.
	ConnectOnStart bool
}
type Service struct {
	commands chan Command
	mu       sync.Mutex
	cancel   context.CancelFunc
}
type process struct {
	next           time.Time
	attempts       int
	found          Candidate
	waitingHistory Summary
	status         string
}
type worker struct {
	Options
	api                *api
	user               account
	state              State
	last               State
	nextList, nextSync time.Time
	active             map[string]*process
	copies             map[string]*replica
	now                func() time.Time
	processes          func(context.Context) ([]tracker.Process, error)
	read               func(context.Context, tracker.Process, string, func(string) bool) (tracker.CampReading, error)
}

func newWorker(o Options) *worker {
	return &worker{Options: o, api: newAPI(), active: map[string]*process{}, copies: map[string]*replica{}, now: time.Now, processes: tracker.CampProcesses, read: tracker.ReadCampGame}
}

// Run one serialized sync loop for the lifetime of the native launcher.
func Start(ctx context.Context, o Options) *Service {
	s := &Service{commands: make(chan Command, 1)}
	go s.run(ctx, newWorker(o))
	return s
}
func (s *Service) Do(c Command) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	if c.Action != "cancel" {
		select {
		case s.commands <- c:
		default:
			// Coalesce rapid clicks. Never lose a disconnect behind a refresh.
			select {
			case <-s.commands:
			default:
			}
			s.commands <- c
		}
	}
}

func (w *worker) initialCommand() Command {
	if c, err := readCredentials(w.authPath()); err == nil {
		w.api.token, w.user = c.Token, c.Account
	} else if !w.ConnectOnStart && !errors.Is(err, os.ErrNotExist) {
		w.state.Problem = "授权记录无法读取，请重新连接旅人营地"
	}
	if w.ConnectOnStart {
		return Command{Action: "login"}
	}
	return Command{}
}

func (s *Service) run(ctx context.Context, w *worker) {
	cmd := w.initialCommand()
	if cmd.Action == "" {
		w.emit()
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.mu.Lock()
		task, cancel := context.WithCancel(ctx)
		s.cancel = cancel
		s.mu.Unlock()
		if cmd.Action != "" {
			w.state.Busy = true
			w.state.Authorizing = cmd.Action == "login" && w.api.token == ""
			w.state.Problem = ""
			w.emit()
		}
		if cmd.Action != "" {
			w.state.MismatchRegion, w.state.MismatchUID = "", ""
		}
		err := w.perform(task, cmd)
		if err != nil && !errors.Is(err, context.Canceled) {
			if errors.Is(err, errUnauthorized) {
				_ = os.Remove(w.authPath())
				w.forget()
			}
			w.state.Problem = err.Error()
		}
		cancel()
		w.state.Authorizing = false
		w.state.Busy = false
		w.emit()
		select {
		case <-ctx.Done():
			return
		case cmd = <-s.commands:
		case <-ticker.C:
			cmd = Command{}
		}
	}
}

func (w *worker) root() string     { return filepath.Join(w.Directory, "camp") }
func (w *worker) authPath() string { return filepath.Join(w.root(), "authorization.dat") }
func (w *worker) forget() {
	w.api.token = ""
	w.user = account{}
	w.active = map[string]*process{}
	w.copies = map[string]*replica{}
	w.state = State{}
	w.nextList, w.nextSync = time.Time{}, time.Time{}
}
func (w *worker) emit() {
	if w.Changed == nil {
		return
	}
	st := w.state
	st.Username, st.OwnerID = w.user.Username, w.user.OwnerID
	for _, p := range w.user.Profiles {
		if !p.Active || !p.valid() {
			continue
		}
		c := Card{Summary: p}
		for _, pr := range w.active {
			if pr.waitingHistory.matches(p) {
				c.WaitingHistory = true
				break
			}
		}
		if r := w.copies[p.ID]; r != nil && p.matches(r.Remote.Summary) {
			c.Pulls = pullCount(r.Remote.History)
			c.Travelers = len(r.Remote.Affinity)
			c.ProfileAt, c.AffinityAt = r.Remote.ProfileAt, r.Remote.AffinityAt
			c.Synced, c.Pending = r.LastSync, !r.Pending.empty()
			if r.Remote.Profile != nil {
				c.Level = r.Remote.Profile.Level
				c.Nickname = r.Remote.Profile.Nickname
			}
			if !c.Synced.IsZero() {
				c.Mirror = filepath.Join(p.dir(w.root(), w.user.OwnerID), "tracker")
			}
			c.Legacy = r.Legacy
		}
		st.Cards = append(st.Cards, c)
	}
	seen := map[string]bool{}
	for _, pr := range w.active {
		if pr.found.UID != "" && w.binding(pr.found.Key()) == nil && !seen[pr.found.Key()] {
			seen[pr.found.Key()] = true
			st.Discoveries = append(st.Discoveries, pr.found)
		}
	}
	slices.SortFunc(st.Discoveries, func(a, b Candidate) int { return compareKey(a.Key(), b.Key()) })
	if !reflect.DeepEqual(w.last, st) {
		w.last = st
		w.Changed(st)
	}
}
func compareKey(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (w *worker) binding(key string) *Summary {
	for i, p := range w.user.Profiles {
		if p.Active && p.key() == key {
			return &w.user.Profiles[i]
		}
	}
	return nil
}

func (w *worker) refresh(ctx context.Context) error {
	var user account
	if err := w.api.post(ctx, "list", struct{}{}, &user); err != nil {
		return err
	}
	if user.OwnerID == "" || user.Username == "" || (w.user.OwnerID != "" && w.user.OwnerID != user.OwnerID) {
		return errUnauthorized
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !reflect.DeepEqual(user, w.user) {
		if err := (credentials{w.api.token, user}).save(w.authPath()); err != nil {
			return err
		}
		w.user = user
		for id, r := range w.copies {
			if p := w.binding(r.Remote.key()); p == nil || !p.matches(r.Remote.Summary) {
				delete(w.copies, id)
			}
		}
		for _, pr := range w.active {
			pr.next = time.Time{}
		}
		w.nextSync = time.Time{}
	}
	w.nextList = w.now().Add(2 * time.Minute)
	return nil
}

func (w *worker) perform(ctx context.Context, c Command) error {
	if c.Action != "" && c.Action != "login" && c.OwnerID != w.user.OwnerID {
		return errors.New("营地账号已切换，操作已取消")
	}
	if c.Action == "logout" {
		err := os.Remove(w.authPath())
		w.forget()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("未能移除本机授权文件，请在营地撤销权限")
		}
		return nil
	}
	if c.Action == "login" {
		if w.api.token != "" {
			// An upgrade may have a saved grant. Resume it if valid, and
			// never turn a transient connection failure into another login.
			if err := w.tick(ctx); !errors.Is(err, errUnauthorized) {
				return err
			}
			_ = os.Remove(w.authPath())
			w.forget()
			w.state.Busy, w.state.Authorizing = true, true
			w.emit()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.api.authorize(ctx, w.Browser); err != nil {
			return err
		}
		if err := w.refresh(ctx); err != nil {
			w.forget()
			return err
		}
		w.state.Authorizing = false
		w.state.Status = "正在检查游戏与云端档案"
		w.emit()
	}
	if w.api.token == "" {
		return nil
	}
	switch c.Action {
	case "skip", "bind":
		var seen bool
		for _, p := range w.active {
			if p.found == c.Candidate && p.found.UID != "" {
				seen = true
				p.found.Skipped = true
			}
		}
		if !seen {
			return errors.New("游戏账号已切换，请重新检查")
		}
		if c.Action == "skip" {
			return nil
		}
		// A confirmation may have stayed open across a logout or a client
		// restart. Verify the same install and UID before creating the binding.
		if err := w.confirmCandidate(ctx, c.Candidate); err != nil {
			return err
		}
		var result Summary
		if err := w.api.post(ctx, "bind", map[string]string{"region": c.Candidate.Region, "uid": c.Candidate.UID}, &result); err != nil {
			return err
		}
		if !result.Active || !result.valid() || result.key() != c.Candidate.Key() {
			return errors.New("绑定结果与游戏账号不一致")
		}
		w.nextList = time.Time{}
	case "unbind", "legacy":
		p := w.binding(c.Target.key())
		if p == nil || !p.matches(c.Target) {
			return errors.New("绑定状态已变化，请刷新后重试")
		}
		if c.Action == "unbind" {
			if err := w.api.post(ctx, "unbind", update{ID: p.ID, Revision: p.Revision}, nil); err != nil {
				return err
			}
			p.Active = false
			delete(w.copies, p.ID)
			for _, pr := range w.active {
				pr.next = time.Time{}
			}
			w.nextList = time.Time{}
			if err := (credentials{w.api.token, w.user}).save(w.authPath()); err != nil {
				return err
			}
		} else {
			r, err := w.replica(*p)
			if err != nil {
				return err
			}
			groups, err := tracker.LegacyCampGroups(filepath.Join(w.Directory, "tracker"), p.UID)
			if err != nil {
				return err
			}
			r.enqueueHistory(groups)
			r.Legacy = 0
			r.AcceptedLegacy = true
			if err = w.save(*p, r); err != nil {
				return err
			}
		}
	case "sync":
		w.nextList = time.Time{}
		for _, p := range w.active {
			p.next = time.Time{}
		}
	}
	if c.Action != "" {
		w.nextSync = time.Time{}
	}
	return w.tick(ctx)
}

func processKey(region string, proc tracker.Process) string {
	return fmt.Sprintf("%s/%d/%s", region, proc.PID, proc.Path)
}

func (w *worker) confirmCandidate(ctx context.Context, d Candidate) error {
	procs, err := w.processes(ctx)
	if err != nil {
		return err
	}
	for _, proc := range procs {
		pr := w.active[processKey(d.Region, proc)]
		if pr == nil || pr.found.Key() != d.Key() || w.Region(proc) != d.Region {
			continue
		}
		task, cancel := context.WithTimeout(ctx, 45*time.Second)
		now, err := w.read(task, proc, d.Region, func(string) bool { return false })
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && now.UID == d.UID {
			return nil
		}
	}
	for _, pr := range w.active {
		if pr.found.Key() == d.Key() {
			pr.found = Candidate{}
			pr.next = time.Time{}
		}
	}
	return errors.New("无法确认当前游戏账号，请登录后重新检查")
}

func (w *worker) replica(p Summary) (*replica, error) {
	if !p.valid() || !p.Active {
		return nil, errors.New("无效的游戏档案")
	}
	if r := w.copies[p.ID]; r != nil && p.matches(r.Remote.Summary) {
		return r, nil
	}
	r := &replica{Remote: archive{Summary: p}}
	err := load(filepath.Join(p.dir(w.root(), w.user.OwnerID), "sync.json"), r)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("本地营地档案无法读取，已暂停该档案")
	}
	if !p.matches(r.Remote.Summary) {
		w.state.MismatchRegion, w.state.MismatchUID = p.Region, p.UID
		return nil, errors.New("本机档案归属不匹配")
	}
	if !r.AcceptedLegacy {
		groups, _ := tracker.LegacyCampGroups(filepath.Join(w.Directory, "tracker"), p.UID)
		r.Legacy = pullCount(groups)
	}
	w.copies[p.ID] = r
	return r, nil
}
func (w *worker) save(p Summary, r *replica) error {
	return store(filepath.Join(p.dir(w.root(), w.user.OwnerID), "sync.json"), r)
}

func (w *worker) tick(ctx context.Context) error {
	now := w.now()
	var problem error
	if !now.Before(w.nextList) {
		if err := w.refresh(ctx); err != nil {
			if !errors.Is(err, errUnavailable) {
				return err
			}
			problem = err
			w.nextList = now.Add(30 * time.Second)
		} else {
			w.state.Problem = ""
		}
	}
	if err := w.scan(ctx); err != nil {
		problem = err
	}
	due := !now.Before(w.nextSync)
	if due {
		w.nextSync = now.Add(5 * time.Minute)
	}
	for _, p := range w.user.Profiles {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !p.Active {
			continue
		}
		r, err := w.replica(p)
		if err != nil {
			problem = err
			continue
		}
		if !due && (r.Pending.empty() || now.Before(r.retry)) {
			continue
		}
		if err = w.exchange(ctx, p, r); err != nil {
			if errors.Is(err, errUnauthorized) {
				return err
			}
			problem = err
			r.retry = now.Add(30 * time.Second)
			w.nextList = r.retry
			w.nextSync = r.retry
		} else {
			w.state.Problem = ""
		}
	}
	return problem
}
func (w *worker) exchange(ctx context.Context, p Summary, r *replica) error {
	for _, item := range r.Earlier {
		if err := w.api.post(ctx, "sync", update{p.ID, p.Revision, item}, nil); err != nil {
			return err
		}
	}
	batches, err := historyBatches(r.Pending.History)
	if err != nil {
		return err
	}
	pending := r.Pending
	for i, batch := range batches {
		if i == len(batches)-1 {
			pending.History = batch
			break
		}
		if err := w.api.post(ctx, "sync", update{p.ID, p.Revision, data{History: batch}}, nil); err != nil {
			return err
		}
	}
	var result archive
	if err := w.api.post(ctx, "sync", update{p.ID, p.Revision, pending}, &result); err != nil {
		return err
	}
	if !p.matches(result.Summary) || result.History == nil {
		if !p.matches(result.Summary) {
			w.state.MismatchRegion, w.state.MismatchUID = p.Region, p.UID
		}
		return errors.New("营地返回了不匹配的档案，已停止合并")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	dir := filepath.Join(p.dir(w.root(), w.user.OwnerID), "tracker")
	if _, err := os.Stat(filepath.Join(dir, p.UID+".json")); err != nil || !reflect.DeepEqual(result.data, r.Remote.data) {
		if err = tracker.RestoreCamp(ctx, dir, p.Region, p.UID, result.History, result.Affinity, result.AffinityAt); err != nil {
			return err
		}
	}
	next := replica{Remote: result, LastSync: w.now(), Legacy: r.Legacy, AcceptedLegacy: r.AcceptedLegacy}
	if err := w.save(p, &next); err != nil {
		return err
	}
	*r = next
	return nil
}
func (w *worker) scan(ctx context.Context) error {
	procs, err := w.processes(ctx)
	if err != nil {
		for _, pr := range w.active {
			pr.waitingHistory = Summary{}
		}
		return err
	}
	running := map[string]*process{}
	w.state.Status = "等待游戏启动"
	var problem error
	for _, proc := range procs {
		region := w.Region(proc)
		if region == "" {
			w.state.Status = "请先在工具箱确认游戏安装目录和区服"
			continue
		}
		key := processKey(region, proc)
		pr := w.active[key]
		if pr == nil {
			pr = &process{}
		}
		running[key] = pr
		if w.now().Before(pr.next) {
			w.state.Status = pr.status
			continue
		}
		task, cancel := context.WithTimeout(ctx, 45*time.Second)
		read, readErr := w.read(task, proc, region, func(uid string) bool { return w.binding(region+"/"+uid) != nil })
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		complete := false
		pr.waitingHistory = Summary{}
		if readErr != nil {
			pr.found = Candidate{}
			pr.status = "等待游戏加载，稍后重试"
			if !errors.Is(readErr, context.DeadlineExceeded) {
				pr.status = readErr.Error()
			}
		} else if p := w.binding(region + "/" + read.UID); p == nil {
			skip := pr.found.UID == read.UID && pr.found.Skipped || slices.ContainsFunc(w.user.Profiles, func(s Summary) bool { return !s.Active && s.Region == region && s.UID == read.UID })
			pr.found = Candidate{region, read.UID, read.Profile.Nickname, read.Profile.Level, skip}
			pr.status = "发现未绑定账号"
			complete = true
		} else {
			pr.found = Candidate{}
			if len(read.History) == 0 {
				pr.waitingHistory = *p
			}
			r, e := w.replica(*p)
			if e != nil {
				problem = e
				continue
			}
			hadPending := !r.Pending.empty()
			affinityReady := r.observe(read, w.now().UnixMilli())
			if hadPending || !r.Pending.empty() {
				if e = w.save(*p, r); e != nil {
					problem = e
				}
			}
			switch {
			case !read.Profile.Complete():
				pr.status = "正在补读个人资料，请打开游戏好友页"
			case !affinityReady:
				pr.status = "正在补读好感度，请打开旅人页"
			case len(read.History) == 0:
				pr.status = "等待游戏加载招募记录"
			default:
				pr.status = "游戏运行中，正在自动同步"
				complete = true
			}
		}
		if complete {
			pr.attempts = 0
			pr.next = w.now().Add(3 * time.Minute)
		} else {
			pr.attempts = min(4, pr.attempts+1)
			pr.next = w.now().Add((5 * time.Second) << pr.attempts)
		}
		w.state.Status = pr.status
	}
	w.active = running
	return problem
}
