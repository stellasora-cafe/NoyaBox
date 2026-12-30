// SPDX-License-Identifier: MIT
package diagnostics

import (
	"encoding/json"
	"fmt"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/stellasora-cafe/noyabox"
)

const maxZIP = 64 << 10

func (e Event) schema() int {
	if e.Record != nil && e.Record.Fault != nil {
		return 4
	}
	return 3
}
func (e Event) remote() bool {
	if e.Kind.Remote() {
		return true
	}
	if e.Kind == Crash {
		return e.schema() == 4 && e.Record.ID == e.Local && e.IssueID == ""
	}
	return e.schema() == 4 && one(e.Op, "install update repair launch patch verify check apply") && e.Kind != PatchWaiting
}
func (e Event) Failure() string {
	if e.schema() != 4 {
		return ""
	}
	causes := e.Record.Fault.Causes
	var file, reason, leaf string
	for _, c := range causes {
		if file == "" && c.File != nil {
			file = c.File.Path
		}
		if strings.HasSuffix(c.Message, " [redacted]") && strings.HasPrefix(c.Type, "*fmt.") || c.Message == "[cause]" || c.Message == "errors.Join" || c.Message == "[redacted]" || c.Message == "" {
			continue
		}
		if reason == "" {
			reason = strings.TrimSpace(strings.ReplaceAll(c.Message, "[cause]", ""))
		}
		leaf = c.Message
		if c.Errno != 0 {
			leaf += fmt.Sprintf("（Windows %d）", c.Errno)
		}
	}
	if reason == "" {
		reason = "部分错误内容已隐藏"
	}
	if leaf != "" && strings.HasPrefix(leaf, reason) {
		reason = leaf
	} else if leaf != "" && !strings.Contains(reason, leaf) {
		reason += " · " + leaf
	}
	if file != "" && !strings.Contains(reason, file) {
		reason += "\n" + file
	}
	return reason
}

var commitRE = regexp.MustCompile("^[a-f0-9]{40}$")

func buildInfo() object {
	b := object{"mode": "release", "commit": "unavailable"}
	if noyabox.DevBuild {
		b["mode"] = "development"
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, x := range info.Settings {
			if x.Key == "vcs.revision" && commitRE.MatchString(x.Value) {
				b["commit"] = x.Value
			}
			if x.Key == "vcs.modified" && x.Value == "true" {
				b["modified"] = 1
			}
		}
	}
	return b
}
func detailSummary(e Event, release string) string {
	record := e.Record
	last := "未记录"
	phase, where, resource, rollback := "operation", "未捕获", "未记录", "未记录"
	for _, s := range record.Steps {
		if s.Phase == "rollback" {
			rollback = s.Result
		}
		if phase == "operation" && s.Result == "ok" && s.Phase != "rollback" {
			last = s.Phase
		}
		if s.Result == "retry" {
			phase = "operation"
		}
		if phase == "operation" && (s.Result == "failed" || s.Result == "panic") && s.Phase != "operation" && s.Phase != "rollback" {
			phase = s.Phase
		}
	}
	// Follow the first failing branch through wrappers. Errno leaves often
	// have no stack, so retain their nearest caller, not a later retry.
	branch := 0
	for i, c := range record.Fault.Causes {
		if c.Parent == branch {
			branch = i + 1
			if len(c.Stack) > 0 {
				where = c.Stack[0]
			}
		} else if where == "未捕获" && len(c.Stack) > 0 {
			where = c.Stack[0]
		}
		if resource == "未记录" && c.File != nil && c.File.Path != "" {
			resource = c.File.Path
		}
	}
	if e.Patch != nil && phase == "operation" {
		phase = e.Patch.Stage
	}
	advice := e.Advice
	if advice == "" {
		advice = e.Kind.Rule().Tip
	}
	versions := ""
	if a := e.Patch; a != nil {
		version := func(v string) string {
			if v == "" || v == Unknown {
				return "未记录"
			}
			return v
		}
		revision := "未记录"
		if a.Revision > 0 {
			revision = Number(a.Revision)
		}
		versions = fmt.Sprintf("\n游戏与资源  %s / %s\n基础包与修订  %s / %s\n写入与还原计数  %d / %d", version(a.Local.Game), version(a.Local.Resource), version(a.Package.Game), revision, a.Counts.Written, a.Counts.Restored)
	}
	return fmt.Sprintf("操作  %s / %s / %s\n工具箱  %s%s\n异常  %s\n位置  %s\n上次成功  %s\n涉及资源  %s\n回滚记录  %s\n建议检查  %s\n", e.Region, e.Op, phase, release, versions, e.Failure(), where, last, resource, rollback, advice)
}
func (s Snapshot) detailed(auto, hardware bool, count int) (Bundle, error) {
	e := s.Event
	r := e.Kind.Rule()
	data := e.Record
	if e.Kind == PatchFailure {
		r.Code = "patch_failed"
	}
	if r.Code == "unknown" {
		for _, cause := range data.Fault.Causes {
			if cause.HTTP >= 400 {
				r.Code, r.Stage = "http_error", "fetch"
				break
			}
			switch cause.Errno {
			case 2, 3:
				r.Code = "file_missing"
			case 5:
				r.Code = "access_denied"
			case 32:
				r.Code = "sharing_violation"
			case 206:
				r.Code = "path_too_long"
			}
			if r.Code != "unknown" {
				break
			}
		}
	}
	if e.Advice == "" {
		e.Advice = r.Tip
	}
	family := r.Family
	if family == "local" {
		family = "operation.failure"
	}
	names := []string{"summary.txt", "fault.json", "system.json", "launcher.json", "timeline.json"}
	m := object{"schema": 4, "policy": 4, "kind": "manual", "release": s.Release, "family": family, "entries": names}
	if auto {
		m["kind"] = "auto"
	} else if e.IssueID != "" {
		m["issue_id"] = e.IssueID
	}
	fault := object{"stage": r.Stage, "code": r.Code, "trace": data.ID, "error": data.Fault, "dropped": data.Dropped, "occurrences": min(count, 129), "advice": e.Advice}
	if e.Patch != nil {
		fault["patch"] = e.Patch
	}
	cfg := object{"distribution": map[bool]string{true: "installed", false: "standalone"}[s.Installed], "op": e.Op, "build": buildInfo()}
	if e.Region != "" {
		cfg["region"] = e.Region
	}
	if e.Source != "" {
		cfg["source"] = e.Source
		cfg["retries"] = e.Retries
		cfg["resume"] = e.Resume
		cfg["limit_mib"] = e.Limit
	}
	sys := object{"probe": "not_authorized"}
	if hardware {
		sys = blank(e.Kind)
		for k, v := range probe(s) {
			if v == nil {
				continue
			}
			if sub, ok := sys[k].(object); ok {
				if values, ok := v.(object); ok {
					for key, val := range values {
						if val != nil {
							sub[key] = val
						}
					}
				}
				continue
			}
			sys[k] = v
		}
		if sys["windows"] == Unknown {
			sys["probe"] = "failed"
		} else {
			sys["probe"] = "ok"
		}
	}
	var b Bundle
	for i, x := range []any{m, detailSummary(e, s.Release), fault, sys, cfg, data.Steps} {
		name := append([]string{"manifest.json"}, names...)[i]
		var raw []byte
		if i == 1 {
			raw = []byte(x.(string))
		} else {
			buf, err := json.Marshal(x)
			if err != nil {
				return nil, err
			}
			var tree any
			if json.Unmarshal(buf, &tree) != nil {
				return nil, ErrInvalid
			}
			raw, err = json.Marshal(tree)
			if err != nil {
				return nil, err
			}
		}
		if len(raw) > []int{1024, 4096, 26624, 6144, 2048, 24576}[i] {
			return nil, ErrInvalid
		}
		b = append(b, Document{name, raw})
	}
	return b, nil
}
