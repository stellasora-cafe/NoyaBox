// SPDX-License-Identifier: MIT
// Package diagnostics owns the only serializable report types. No error strings,
// raw identifiers, paths, environment, tracker objects or settings files.
package diagnostics

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"hash/crc32"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const Policy = "1.5/diagnostics-3/ref-1/30d/hardware-2"
const grantPolicy = 5
const remoteDays = 30
const Unknown = "unknown"

var releaseRE = regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$`)
var uidRE = regexp.MustCompile(`^[1-9][0-9]{4,14}$`)
var ErrInvalid = errors.New("诊断内容未通过检查")

// A Kind cannot carry arbitrary text. The entire remote event vocabulary is here.
type Kind uint8

const (
	Other Kind = iota
	Signature
	UpdateHash
	SwapDenied
	SwapBusy
	Restore
	BadRange
	Readback
	ReplaceBusy
	ReplaceDenied
	Launch
	Patch
	Account
	Network
	Space
	Startup
	Display
	Finish
	PartialRepair
	Stall
	PatchBlocked
	PatchFailure
	PatchSummary
	PatchRecovered
	PatchSuccess
	PatchWaiting
	Pressure
	Traffic
)

type rule struct {
	Family, Stage, Code string
	Win32               int
	Tip                 string
}

var rules = []rule{
	{"local", "operation", "unknown", 0, "请重试，若问题持续可保存诊断包。"},
	{"app.update", "verify_feed", "signature_invalid", 0, "更新清单未通过签名验证。请停止安装，稍后从官方渠道重试。"},
	{"app.update", "verify_file", "hash_mismatch", 0, "更新文件校验失败。请重新检查更新，不要运行未验证文件。"},
	{"app.update", "swap", "replace_failed", 5, "程序目录拒绝写入。请核对安装目录的权限。"},
	{"app.update", "swap", "replace_failed", 32, "更新文件正被占用。请退出其他工具箱实例后重试。"},
	{"app.update", "rollback", "restore_failed", 0, "自动恢复失败。请保留原程序备份并联系维护者。"},
	{"game.transfer", "range", "bad_range", 0, "服务器返回的续传范围不符。请检查代理或切换网络后重试。"},
	{"game.transfer", "readback", "hash_mismatch", 0, "文件回读校验未通过。请检查磁盘空间和网络，再试修复。"},
	{"game.transfer", "replace", "sharing_violation", 32, "文件校验通过，但替换时被占用。请退出游戏再修复。"},
	{"game.transfer", "replace", "access_denied", 5, "文件替换被拒绝。请检查游戏目录写入权限。"},
	{"local", "launch", "launch_failed", 0, "启动未完成。请检查游戏是否正在运行，必要时修复文件。"},
	{"local", "patch", "patch_failed", 0, "补丁未完成。请保留备份，检查客户端版本并尝试还原。"},
	{"local", "sync", "identity_mismatch", 0, "档案身份不符，已停止合并。请核对区服和绑定。"},
	{"local", "fetch", "network", 0, "请检查网络连接后重试。"},
	{"local", "write", "disk_full", 112, "空间不足。请为游戏和临时文件腾出空间。"},
	{"local", "init", "startup", 0, "启动组件未就绪。请检查工具箱安装。"},
	{"local", "display", "display", 0, "检查显示比例和显卡驱动。"},
	{"local", "complete", "ok", 0, "操作已完成。"},
	{"game.transfer", "persistent", "partial_repair", 0, "基础包已完成，热更资源修复未完成。请保留已有文件，再检查网络和游戏版本。"},
	{"local", "post_wait", "recovered", 0, "窗口出现过长时间未响应。请检查显卡驱动和显示缩放。"},
	{"patch.blocked", "availability", "install_disabled", 0, "基础包校验或分片检查阻止了安装。可刷新状态，避免反复修复游戏。"},
	{"patch.failure", "patch", "patch_blocked", 0, "补丁处理受阻，请核对版本、原件与备份。"},
	{"local", "patch", "patch_state", 0, "补丁状态摘要，请核对版本和所需模块。"},
	{"local", "availability", "available_again", 0, "此前不可用的基础包现已可用。"},
	{"local", "patch", "file_result", 0, "仅验证文件和所选模块，无法确认游戏内画面效果。"},
	{"local", "availability", "waiting", 0, "暂时不能安装，请先完成游戏更新或等待适配。"},
	{"network.pressure", "background", "repeated_pressure", 0, "后台请求出现流量或请求量异常并伴随失败，不能据此认定其他应用受影响。"},
	{"local", "network", "network_summary", 0, "仅统计本工具箱近五分钟的业务请求，不读取其他应用流量。"},
}

func (k Kind) Rule() rule {
	if int(k) >= len(rules) {
		return rules[0]
	}
	return rules[k]
}
func (k Kind) Remote() bool {
	return k >= Signature && k <= ReplaceDenied || k == PartialRepair || k == PatchBlocked || k == PatchFailure || k == Pressure
}
func (k Kind) volume() string {
	switch k {
	case SwapDenied, SwapBusy, Restore:
		return "program"
	case ReplaceBusy, ReplaceDenied, Space:
		return "game"
	}
	return ""
}

type Event struct {
	IssueRelease                                        string          `json:"issue_release,omitempty"`
	IssueID                                             string          `json:"issue_id,omitempty"`
	Patch                                               *evidence.Patch `json:"patch,omitempty"`
	At                                                  int64
	Kind                                                Kind
	Region, Op, Limit, Resume, Source, Retries, Elapsed string
}

func one(v, allowed string) bool { return slices.Contains(strings.Fields(allowed), v) }
func (e Event) Valid() bool {
	if e.IssueID != "" && !ValidReference(e.IssueID) || e.IssueRelease != "" && !releaseRE.MatchString(e.IssueRelease) {
		return false
	}
	if int(e.Kind) >= len(rules) || !one(e.Elapsed, "lt250ms b250ms_1s b1_5s b5_15s b15_60s ge60s unknown") {
		return false
	}
	if e.Kind >= PatchBlocked && e.Kind <= PatchWaiting {
		p := e.Patch
		if p == nil || !p.Valid(e.Region) || e.Limit+e.Resume+e.Source+e.Retries != "" {
			return false
		}
		if e.Kind == PatchBlocked {
			return e.Op == "status" && p.Stage == "availability" && p.Blocked()
		}
		if e.Kind == PatchFailure {
			return one(e.Op, "patch repair") && (e.Op == "repair") == strings.HasPrefix(p.Stage, "repair_") && p.Failed()
		}
		return one(e.Op, "patch repair status")
	}
	if e.Patch != nil {
		return false
	}
	if e.Kind == Pressure || e.Kind == Traffic {
		return e.Op == "network" && e.Region+e.Limit+e.Resume+e.Source+e.Retries == ""
	}
	if e.Kind.Rule().Family == "app.update" {
		if e.Region+e.Limit+e.Resume+e.Source+e.Retries != "" {
			return false
		}
		switch e.Kind {
		case Signature:
			return e.Op == "check"
		case UpdateHash:
			return one(e.Op, "check apply")
		default:
			return e.Op == "apply"
		}
	}
	if !one(e.Region, "cn bili tw jp intl kr") {
		return false
	}
	if e.Kind == PartialRepair && (e.Op != "repair" || !one(e.Region, "cn bili jp")) {
		return false
	}
	if e.Kind.Rule().Family == "game.transfer" {
		return one(e.Op, "install update repair") && one(e.Limit, "off 1 5 10 25 50 mixed unknown") && one(e.Resume, "none accepted206 restart200 bad_range complete_part mixed unknown") && (e.Kind != BadRange || e.Resume == "bad_range") && one(e.Source, "primary backup both unknown") && one(e.Retries, "0 1 2_3 4_plus unknown")
	}
	return one(e.Op, "install update repair launch patch sync display startup other") && e.Resume+e.Limit+e.Retries+e.Source == ""
}
func Duration(d time.Duration) string {
	for i, b := range []time.Duration{250 * time.Millisecond, time.Second, 5 * time.Second, 15 * time.Second, time.Minute} {
		if d < b {
			return []string{"lt250ms", "b250ms_1s", "b1_5s", "b5_15s", "b15_60s"}[i]
		}
	}
	return "ge60s"
}

type Document struct {
	Name    string
	Content []byte
}
type Bundle []Document

func (b Bundle) Preview() string {
	var out bytes.Buffer
	for _, d := range b {
		out.WriteString(d.Name + "\n")
		_ = json.Indent(&out, d.Content, "", "  ")
		out.WriteString("\n\n")
	}
	return out.String()
}
func (b Bundle) ZIP() ([]byte, error) {
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, d := range b {
		n := uint64(len(d.Content))
		w, err := z.CreateRaw(&zip.FileHeader{Name: d.Name, Method: zip.Store, CreatorVersion: 20, ReaderVersion: 20, ModifiedDate: 33, ExternalAttrs: 32, CRC32: crc32.ChecksumIEEE(d.Content), CompressedSize64: n, UncompressedSize64: n})
		if err != nil {
			return nil, err
		}
		if _, err = w.Write(d.Content); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	if out.Len() > 16384 {
		return nil, ErrInvalid
	}
	return out.Bytes(), nil
}

type object map[string]any

func (b *Bundle) add(name string, x any) error {
	raw, err := json.Marshal(x)
	if err != nil {
		return err
	}
	n := 1024
	if name == "fault.json" {
		// Sort nested struct keys too. The receiver compares canonical ZIP bytes.
		var sorted object
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&sorted) != nil {
			return ErrInvalid
		}
		raw, err = json.Marshal(sorted)
		if err != nil {
			return err
		}
		n = 4096
	}
	if name == "system.json" {
		n = 4096
	}
	if name == "timeline.json" {
		n = 8192
	}
	if len(raw) > n {
		return ErrInvalid
	}
	*b = append(*b, Document{name, raw})
	return nil
}

type Snapshot struct {
	nonce     string
	Network   []evidence.Stats
	Event     Event
	Release   string
	Installed bool
	Window    uintptr
	Directory string // never serialized
}

func (s Snapshot) Manual(uid string, hardware bool) (Bundle, error) {
	return s.make(false, uid, hardware, 1)
}
func (s Snapshot) make(auto bool, uid string, hardware bool, count int) (Bundle, error) {
	e := s.Event
	if !e.Valid() || auto && (!e.Kind.Remote() || !hardware || uid != "" || !releaseRE.MatchString(s.Release)) {
		return nil, ErrInvalid
	}
	if !auto && e.IssueRelease != "" {
		s.Release = e.IssueRelease
	}
	if !releaseRE.MatchString(s.Release) {
		s.Release = Unknown
	}
	r := e.Kind.Rule()
	names := []string{"fault.json", "system.json", "launcher.json", "timeline.json"}
	kind := "manual"
	if auto {
		kind = "auto"
	}
	if uid != "" {
		if e.Kind != Account || !uidRE.MatchString(uid) {
			return nil, ErrInvalid
		}
		names = append(names, "identity.json")
	}
	m := object{"schema": 3, "policy": 3, "kind": kind, "release": s.Release, "family": r.Family, "entries": names}
	// The remote ZIP stays byte-compatible with v3. Its reference is
	// authenticated by the protected JWE header. A local copy has no envelope.
	if !auto && e.IssueID != "" {
		m["issue_id"] = e.IssueID
	}
	occ := "once"
	if count >= 4 {
		occ = "four_plus"
	} else if count >= 2 {
		occ = "two_three"
	}
	fault := object{"stage": r.Stage, "code": r.Code, "occurrences": occ}
	if e.Patch != nil {
		fault["patch"] = *e.Patch
	}
	if e.Kind == Pressure || e.Kind == Traffic {
		if len(s.Network) > 6 || auto && (len(s.Network) != 1 || !s.Network[0].Abnormal()) {
			return nil, ErrInvalid
		}
		for _, a := range s.Network {
			if !a.Valid() {
				return nil, ErrInvalid
			}
		}
		fault["network"] = append([]evidence.Stats{}, s.Network...)
	}
	if r.Win32 != 0 {
		fault["win32"] = r.Win32
	}
	sys := object{}
	if hardware && e.Kind != Account {
		sys = probe(s)
	}
	cfg := object{"distribution": map[bool]string{true: "installed", false: "standalone"}[s.Installed], "op": e.Op}
	if e.Region != "" {
		cfg["region"] = e.Region
	}
	if r.Family == "game.transfer" {
		cfg["source"] = e.Source
		cfg["limit_mib"] = e.Limit
		cfg["resume"] = e.Resume
		cfg["retries"] = e.Retries
	}
	timeline := []object{}
	if e.Kind == ReplaceBusy || e.Kind == ReplaceDenied {
		timeline = append(timeline, object{"phase": "readback", "state": "ok", "elapsed": Unknown})
	}
	state := "failed"
	if e.Kind == PatchWaiting {
		state = "skipped"
	} else if e.Kind == PartialRepair {
		state = "partial"
	} else if e.Kind == Stall {
		state = "recovered"
	} else if e.Kind == Finish || e.Kind == PatchSuccess || e.Kind == PatchRecovered || e.Kind == Traffic {
		state = "ok"
	}
	timeline = append(timeline, object{"phase": r.Stage, "state": state, "elapsed": e.Elapsed})
	var b Bundle
	for i, x := range []any{m, fault, sys, cfg, timeline} {
		if err := b.add(append([]string{"manifest.json"}, names...)[i], x); err != nil {
			return nil, err
		}
	}
	if uid != "" {
		if err := b.add("identity.json", object{"region": e.Region, "uid": uid}); err != nil {
			return nil, err
		}
	}
	return b, nil
}
func Number(n int) string { return strconv.Itoa(n) }

// Take cancels before showing an automatic package. The displayed bytes can
// never silently resume sending while the player is inspecting them.
func (m *Manager) Take(created int64) Bundle {
	data := m.Preview(created)
	if len(data) == 0 || len(data) > 16384 || m.Act(created, false) != nil {
		return nil
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 5 {
		return nil
	}
	var b Bundle
	for _, f := range z.File {
		if f.Method != zip.Store || f.UncompressedSize64 > 8192 {
			return nil
		}
		offset, err := f.DataOffset()
		if err != nil || offset < 0 || offset+int64(f.UncompressedSize64) > int64(len(data)) {
			return nil
		}
		b = append(b, Document{f.Name, data[offset : offset+int64(f.UncompressedSize64)]})
	}
	return b
}
