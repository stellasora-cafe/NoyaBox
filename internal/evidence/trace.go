// SPDX-License-Identifier: MIT
package evidence

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

// Events belong to one operation. seq is the parent link target, never a
// process or account identifier. Local session IDs are not part of this type.
type Step struct {
	Seq      int              `json:"seq"`
	Parent   int              `json:"parent"`
	At       int64            `json:"at_ms"`
	Offset   int64            `json:"offset_ms"`
	Duration int64            `json:"duration_ms"`
	Level    string           `json:"level"`
	Module   string           `json:"module"`
	Phase    string           `json:"phase"`
	Result   string           `json:"result"`
	Detail   string           `json:"detail,omitempty"`
	File     *File            `json:"file,omitempty"`
	Metrics  map[string]int64 `json:"metrics,omitempty"`
}
type Record struct {
	ID      string `json:"trace"`
	Steps   []Step `json:"steps"`
	Dropped int    `json:"dropped"`
	Fault   *Fault `json:"fault,omitempty"`
}
type Trace struct {
	mu         sync.Mutex
	data       Patch
	start      time.Time
	record     Record
	phase      string
	module     string
	phaseID    int
	phaseStart time.Time
	seq        int
	sink       func(Step)
	crash      func(error)
	closed     bool
}

const stepNames = "operation directory running local_version probe manifest select download import version residual backup original cache merge hotfix write verify restore repair_pre repair_base repair_post availability inspect transport readback replace rollback parse rebuild process steam guard scan install check apply update verify_feed verify_file swap launch repair config migration export capture tracker database artwork tray startup window shutdown diagnostic panic read retry partial cleanup extract module"

var metricName = regexp.MustCompile(`^(dns_ms|connect_ms|tls_ms|first_byte_ms|status|range|bytes|limit_mib|bytes_sec|files|valid|missing|damaged|written|restored|skipped|attempt|page|records|duplicates|line|offset|exit_code|revision|modules|size|cached|format|remaining)$`)
var traceID = regexp.MustCompile(`^[a-f0-9]{16}$`)

func (v Step) Valid() bool {
	if v.Seq < 1 || v.Parent < 0 || v.Parent >= v.Seq || v.At <= 0 || v.Offset < 0 || v.Duration < 0 || v.Duration > v.Offset || !one(v.Level, "TRACE DEBUG INFO WARN ERROR FATAL") || !one(v.Module, "app game patch tracker network diagnostics") || !one(v.Result, "start ok failed skipped retry cancelled waiting partial observed panic") || !one(v.Phase, stepNames) || v.Detail != "" && Clean(v.Detail) != v.Detail || v.File != nil && (*v.File != v.File.clean() || *v.File == (File{})) || len(v.Metrics) > 16 {
		return false
	}
	for k, n := range v.Metrics {
		if !metricName.MatchString(k) || n < 0 || n > 1<<50 {
			return false
		}
	}
	return true
}
func (r Record) Valid() bool {
	if !traceID.MatchString(r.ID) || r.Dropped < 0 || len(r.Steps) < 1 || len(r.Steps) > 96 || r.Fault != nil && !r.Fault.Valid() {
		return false
	}
	prev := 0
	for _, v := range r.Steps {
		if !v.Valid() || v.Seq <= prev {
			return false
		}
		prev = v.Seq
	}
	return true
}
func ID() string { var b [8]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func Begin(ctx context.Context, p Patch, sink func(Step)) (context.Context, *Trace) {
	t := &Trace{data: p, start: time.Now(), record: Record{ID: ID()}, sink: sink}
	t.add(Step{Phase: "operation", Result: "start", Module: "app", Level: "INFO"}, time.Time{})
	return context.WithValue(ctx, contextKey{}, t), t
}
func From(ctx context.Context) *Trace {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(contextKey{}).(*Trace)
	return t
}
func (t *Trace) First() Step { return t.record.Steps[0] }
func (t *Trace) ID() string  { return t.record.ID }
func (t *Trace) add(v Step, start time.Time) int {
	if t.closed {
		return 0
	}
	now := time.Now()
	t.seq++
	v.Seq = t.seq
	v.At = now.UnixMilli()
	v.Offset = now.Sub(t.start).Milliseconds()
	if !start.IsZero() {
		v.Duration = min(v.Offset, max(0, now.Sub(start).Milliseconds()))
	}
	if v.Detail != "" {
		v.Detail = Clean(v.Detail)
	}
	if v.File != nil {
		f := v.File.clean()
		if f == (File{}) {
			v.File = nil
		} else {
			v.File = &f
		}
	}
	if !v.Valid() {
		t.record.Dropped++
		return 0
	}
	if len(t.record.Steps) == 96 {
		// Keep the beginning and causal transitions in preference to request samples.
		remove := 8
		for i, s := range t.record.Steps {
			if i > 0 && s.Level == "TRACE" {
				remove = i
				break
			}
		}
		t.record.Steps = append(t.record.Steps[:remove], t.record.Steps[remove+1:]...)
		t.record.Dropped++
	}
	t.record.Steps = append(t.record.Steps, v)
	if t.sink != nil {
		t.sink(v)
	}
	return v.Seq
}
func (t *Trace) endPhase(result string) {
	if t.phaseID == 0 {
		return
	}
	level := "INFO"
	if result == "failed" {
		level = "ERROR"
	} else if result == "panic" {
		level = "FATAL"
	}
	t.add(Step{Phase: t.phase, Module: t.module, Level: level, Parent: t.phaseID, Result: result}, t.phaseStart)
	t.phaseID = 0
}
func (t *Trace) advance(module, phase string) {
	if t.phase == phase && module == t.module {
		return
	}
	t.endPhase("ok")
	t.module, t.phase, t.phaseStart = module, phase, time.Now()
	t.phaseID = t.add(Step{Phase: phase, Module: module, Level: "DEBUG", Result: "start", Parent: 1}, time.Time{})
}
func Phase(ctx context.Context, module, phase string) {
	if t := From(ctx); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.advance(module, phase)
	}
}
func Note(ctx context.Context, v Step) {
	if t := From(ctx); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		if v.Parent == 0 {
			v.Parent = max(1, t.phaseID)
		}
		if v.Level == "" {
			v.Level = "INFO"
		}
		if v.Module == "" {
			v.Module = t.module
			if v.Module == "" {
				v.Module = "app"
			}
		}
		if v.Phase == "" {
			v.Phase = t.phase
			if v.Phase == "" {
				v.Phase = "operation"
			}
		}
		if v.Result == "" {
			v.Result = "observed"
		}
		t.add(v, time.Time{})
	}
}
func Span(ctx context.Context, module, phase string) func(Step) {
	t := From(ctx)
	if t == nil {
		return func(Step) {}
	}
	t.mu.Lock()
	start := time.Now()
	parent := t.add(Step{Module: module, Phase: phase, Level: "TRACE", Result: "start", Parent: max(1, t.phaseID)}, time.Time{})
	t.mu.Unlock()
	return func(v Step) {
		t.mu.Lock()
		defer t.mu.Unlock()
		v.Module, v.Phase, v.Parent = module, phase, parent
		if v.Level == "" {
			v.Level = "TRACE"
		}
		t.add(v, start)
	}
}
func (t *Trace) Finish(result string, err error) Record {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.endPhase(result)
		level := "INFO"
		if err != nil {
			f := Describe(err)
			t.record.Fault = &f
			level = "ERROR"
		}
		if result == "panic" {
			level = "FATAL"
		}
		t.add(Step{Module: "app", Phase: "operation", Result: result, Level: level, Parent: 1}, t.start)
		t.closed = true
		for {
			b, _ := json.Marshal(t.record.Steps)
			if len(b) <= 24576 {
				break
			}
			t.record.Steps = append(t.record.Steps[:1], t.record.Steps[2:]...)
			t.record.Dropped++
		}
	}
	return t.record
}

// Carry keeps the independent lifetime of an engine job.
func Carry(dst, src context.Context) context.Context {
	if t := From(src); t != nil {
		return context.WithValue(dst, contextKey{}, t)
	}
	return dst
}

// Install a local crash sink before handing this context to any child workers.
func (t *Trace) OnCrash(f func(error)) { t.crash = f }
func Guard(ctx context.Context) {
	if value := recover(); value != nil {
		if trace := From(ctx); trace != nil && trace.crash != nil {
			err, ok := value.(error)
			if !ok {
				if s, ok := value.(string); ok {
					err = errors.New(Clean(s))
				} else {
					err = fmt.Errorf("panic: %T", value)
				}
			}
			trace.crash(Capture(err))
		}
		panic(value)
	}
}
