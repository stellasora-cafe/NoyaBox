// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

type logRow struct {
	Session string `json:"session"`
	Trace   string `json:"trace"`
	Action  string `json:"action"`
	Region  string `json:"region,omitempty"`
	evidence.Step
	Fault *evidence.Fault `json:"fault,omitempty"`
}
type journal struct {
	mu                      sync.Mutex
	disk                    sync.Mutex
	dailyOn, changed        bool
	since, sealed, nextSync int64
	current, previous       dailyBatch
	lastDay                 int64
	dir, session            string
	pending                 []logRow
	disabled                bool
	lost                    int
	wake                    chan struct{}
}

const journalLimit = 512 << 10

func (j *journal) push(r logRow) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.project(r)
	if j.disabled {
		return
	}
	r.Session = j.session
	if len(j.pending) >= 512 {
		if r.Level == "TRACE" {
			j.lost++
			return
		}
		j.pending = j.pending[1:]
		j.lost++
	}
	j.pending = append(j.pending, r)
	if r.Level == "ERROR" || r.Level == "FATAL" || len(j.pending) > 128 {
		select {
		case j.wake <- struct{}{}:
		default:
		}
	}
}
func logName(slot int, ext string) string { return fmt.Sprintf("noyabox-%d.%s", slot, ext) }
func (j *journal) reset(off bool) {
	if j == nil {
		return
	}
	j.disk.Lock()
	defer j.disk.Unlock()
	j.mu.Lock()
	j.disabled = off
	j.pending = nil
	j.mu.Unlock()
	if root, err := os.OpenRoot(j.dir); err == nil {
		defer root.Close()
		for i := range 7 {
			for _, ext := range []string{"jsonl", "log"} {
				_ = root.Remove(logName(i, ext))
			}
		}
		_ = root.Remove(crashFile)
	}
}
func (j *journal) flush() {
	if j == nil {
		return
	}
	j.disk.Lock()
	defer j.disk.Unlock()
	now := time.Now()
	j.mu.Lock()
	if j.disabled || len(j.pending) == 0 && j.lastDay == now.Unix()/day {
		j.mu.Unlock()
		return
	}
	pending := j.pending
	j.pending = nil
	j.mu.Unlock()
	lost := 0
	defer func() {
		if lost > 0 {
			j.mu.Lock()
			j.lost += lost
			j.mu.Unlock()
		}
	}()
	root, err := os.OpenRoot(j.dir)
	if err != nil {
		lost = len(pending)
		return
	}
	defer root.Close()
	slot := int(now.Unix() / day % 7)
	var raw, human bytes.Buffer
	for _, r := range pending {
		b, e := json.Marshal(r)
		if e != nil {
			continue
		}
		raw.Write(b)
		raw.WriteByte('\n')
		fmt.Fprintf(&human, "%s +%dms %s %s %s/%s %s %s #%d %s %s (%dms) %s", time.UnixMilli(r.At).UTC().Format("2006-01-02T15:04:05.000Z"), r.Offset, r.Level, r.Session, r.Module, r.Action, r.Region, r.Trace, r.Seq, r.Phase, r.Result, r.Duration, r.Detail)
		if r.Metrics != nil {
			fmt.Fprint(&human, " ", r.Metrics)
		}
		if r.File != nil {
			b, _ := json.Marshal(r.File)
			fmt.Fprint(&human, " ", string(b))
		}
		if r.Fault != nil {
			for _, c := range r.Fault.Causes {
				fmt.Fprintf(&human, "\n  %s %s %v", c.Type, c.Message, c.Stack)
			}
		}
		human.WriteByte('\n')
	}
	for _, ext := range []string{"jsonl", "log"} {
		name := logName(slot, ext)
		if j.lastDay != now.Unix()/day {
			for i := range 7 {
				n := logName(i, ext)
				if st, e := root.Lstat(n); e == nil && (now.Sub(st.ModTime()) >= 7*24*time.Hour || i == slot && st.ModTime().Unix()/day != now.Unix()/day) {
					_ = root.Remove(n)
				}
			}
		}
		if len(pending) == 0 {
			continue
		}
		data := raw.Bytes()
		if ext == "log" {
			data = human.Bytes()
		}
		if len(data) > journalLimit {
			data = data[len(data)-journalLimit:]
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				data = data[i+1:]
			}
		}
		if info, e := root.Lstat(name); e == nil {
			if !info.Mode().IsRegular() {
				lost++
				continue
			}
			if info.Size()+int64(len(data)) > journalLimit {
				if root.Remove(name) != nil {
					lost++
					continue
				}
			}
		}
		f, e := root.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if e != nil {
			lost++
			continue
		}
		if _, e = f.Write(data); e != nil {
			lost++
		} else if len(pending) > 0 && pending[len(pending)-1].Level == "FATAL" {
			_ = f.Sync()
		}
		_ = f.Close()
	}
	j.lastDay = now.Unix() / day
}
func (m *Manager) Begin(ctx context.Context, op, region string, p evidence.Patch) (context.Context, *evidence.Trace) {
	var id string
	var sink func(evidence.Step)
	if m != nil && m.journal != nil {
		sink = func(s evidence.Step) {
			if id != "" {
				m.journal.push(logRow{Trace: id, Action: op, Region: region, Step: s})
			}
		}
	}
	ctx, t := evidence.Begin(ctx, p, sink)
	id = t.ID()
	if sink != nil {
		sink(t.First())
		t.OnCrash(func(err error) { m.crash(t, op, region, err) })
	}
	return ctx, t
}
func (m *Manager) local(level, phase, result, detail string) {
	if m == nil || m.journal == nil {
		return
	}
	m.journal.push(logRow{Trace: evidence.ID(), Action: phase, Step: evidence.Step{At: time.Now().UnixMilli(), Seq: 1, Level: level, Module: "app", Phase: phase, Result: result, Detail: evidence.Clean(detail)}})
}
func (m *Manager) Note(phase, result, detail string) {
	level := "INFO"
	if result == "failed" {
		level = "WARN"
	}
	m.local(level, phase, result, detail)
}

const crashFile = "noyabox-last-crash.json"
const sessionFile = "noyabox-active-session"

func (m *Manager) startSession() {
	j := m.journal
	if j.disabled {
		m.local("INFO", "startup", "ok", "诊断会话开始")
		return
	}
	if b := read(m.dir, crashFile, 64<<10); len(b) > 0 {
		var e Event
		if json.Unmarshal(b, &e) == nil && e.Kind == Crash && e.Valid() && e.At > time.Now().Unix()-7*day {
			m.logs = append(m.logs, e)
		}
		if root, err := os.OpenRoot(m.dir); err == nil {
			_ = root.Remove(crashFile)
			_ = root.Close()
		}
	} else if len(read(m.dir, sessionFile, 32)) == 16 {
		m.local("WARN", "startup", "observed", "上次会话缺少正常关闭记录")
	}
	_ = save(m.dir, sessionFile, []byte(j.session))
	m.local("INFO", "startup", "ok", "诊断会话开始")
}
func (m *Manager) stopSession() {
	m.local("INFO", "shutdown", "ok", "诊断会话结束")
	m.flush(time.Now().Unix(), true)
	m.journal.flush()
	if root, err := os.OpenRoot(m.dir); err == nil {
		_ = root.Remove(sessionFile)
		_ = root.Close()
	}
}

// Use directly with defer on the business goroutine. Never resume after panic.
func (m *Manager) Guard(t *evidence.Trace, op, region string) {
	if v := recover(); v != nil {
		if m != nil && m.journal != nil {
			err, ok := v.(error)
			if !ok {
				if msg, ok := v.(string); ok {
					err = fmt.Errorf("panic: %s", evidence.Clean(msg))
				} else {
					err = fmt.Errorf("panic: %T", v)
				}
			}
			m.crash(t, op, region, evidence.Capture(err))
		}
		panic(v)
	}
}
func (m *Manager) crash(t *evidence.Trace, op, region string, err error) {
	if m.Preferences().NoLog {
		return
	}
	if t == nil {
		_, t = m.Begin(context.Background(), op, region, evidence.Patch{})
	}
	r := t.Finish("panic", err)
	s := Snapshot{Release: m.release, Event: Event{Kind: Crash, Advice: Crash.Rule().Tip, Op: op, Region: region, Elapsed: Unknown, At: time.Now().Unix(), Record: &r}}
	s.Identify()
	if s.Event.Valid() {
		b, _ := json.Marshal(s.Event)
		_ = save(m.dir, crashFile, b)
	}
	m.journal.push(logRow{Trace: r.ID, Action: op, Region: region, Step: r.Steps[len(r.Steps)-1], Fault: r.Fault})
	m.journal.flush()
}
