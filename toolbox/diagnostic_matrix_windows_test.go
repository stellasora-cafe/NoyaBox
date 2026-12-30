// SPDX-License-Identifier: MIT
package toolbox

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stellasora-cafe/noyabox"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

// The injected values are inputs to production classification, serialization
// and rendering. This does not claim to reproduce a full game installation.
type diagnosticCase struct{ id, action, stage, reason, message, want string }

var diagnosticCases = []diagnosticCase{
	{"01", launchGameAction, "directory", "", "", "游戏目录"},
	{"02", verifyGame, "scan", "", "", "游戏目录"},
	{"03", installGame, "directory", "", "", "权限"},
	{"05", installGame, "write", "", "", "空间不足"},
	{"06", installGame, "write", "", "", "路径过长"},
	{"07", verifyGame, "scan", "", "", "游戏目录"},
	{"08", locAdaptive, "running", "", "请关闭游戏后再安装补丁。", "关闭游戏"},
	{"09", locAdaptive, "version", "waiting_update", "请先启动游戏完成资源更新。", "更新"},
	{"10", locAdaptive, "select", "mismatch", "基础包与客户端版本不一致", "版本"},
	{"11", locAdaptive, "version", "unpublished", "当前游戏版本暂未适配。", "暂未适配"},
	{"12", locAdaptive, "download", "missing_package", "", "文件暂时不可用"},
	{"14", installGame, "download", "", "", "网络"},
	{"15", installGame, "download", "", "", "网络"},
	{"16", installGame, "download", "", "", "网络"},
	{"17", installGame, "download", "", "", "网络"},
	{"18", installGame, "download", "", "", "继续下载"},
	{"19", installGame, "download", "", "", "网络"},
	{"21", locImport, "import", "bad_import", "", "离线包"},
	{"22", locImport, "import", "bad_import", "补丁格式不受支持", "离线包"},
	{"23", locAdaptive, "original", "missing_original", "未找到原版资源", "原"},
	{"24", locAdaptive, "cache", "cache_error", "缓存文件校验不符", "缓存"},
	{"25", locAdaptive, "residual", "stale_patch", "请先还原原版，再安装新补丁", "还原"},
	{"26", locAdaptive, "backup", "no_backup", "原版备份缺失", "备份"},
	{"27", locAdaptive, "backup", "no_backup", "原版备份校验不符", "备份"},
	{"28", locAdaptive, "original", "read_failed", "资源表读取失败", "补丁"},
	{"30", locAdaptive, "write", "write_failed", "", "权限"},
	{"31", locAdaptive, "verify", "verify_failed", "写入后资源校验不一致", "校验"},
	{"32", locAdaptive, "write", "write_failed", "资源替换失败", "写入"},
	{"33", locAdaptive, "write", "write_failed", "资源替换失败", "写入"},
	{"34", locAdaptive, "merge", "merge_failed", "模块 standing 未找到对应资源", "合并"},
	{"36", installGame, "download", "", "", ""},
	{"51", repairGame, "repair_post", "", "热更新文件损坏", "修复"},
	{"52", "apply", "verify_file", "", "更新程序校验不符", "更新"},
	{"53", installGame, "write", "", "", "权限"},
}

func injectFailure(t *testing.T, ctx context.Context, c diagnosticCase, dir string, rate *downloadRate) error {
	t.Helper()
	path := filepath.Join(dir, "中文 [test] LEAK_CANARY", "missing")
	if isLocAction(c.action) {
		if c.id == "21" {
			src := filepath.Join(dir, "offline.zip")
			if err := os.WriteFile(src, []byte("bad zip"), 0600); err != nil {
				t.Fatal(err)
			}
			s := defaultPatchSettings(regionCN)
			s.JPLocEnabledModules = []string{"disc"}
			_, err := runLocAction(ctx, newPatchManager(dir, regionCN, s), regionCN, s, dir, locImport, src, rate, func(string, int, int) {})
			return err
		}
		if c.reason != "" {
			evidence.Mark(ctx, c.stage, c.reason)
		} else {
			evidence.Phase(ctx, "patch", c.stage)
		}
	} else {
		evidence.Phase(ctx, "game", c.stage)
	}
	var err error
	switch c.id {
	case "01", "02", "07":
		if c.id == "07" {
			if e := os.Mkdir(filepath.Dir(path), 0700); e != nil {
				t.Fatal(e)
			}
		}
		_, err = os.Stat(path)
	case "03", "05", "06", "30", "53":
		errno := map[string]syscall.Errno{"03": 5, "05": 112, "06": 206, "30": 5, "53": 5}[c.id]
		err = &os.PathError{Op: "write", Path: path, Err: errno}
		if c.id == "53" {
			err = errors.Join(fmt.Errorf("写入资源失败: %w", err), errors.New("读取失败 Cookie: session=LEAK_CANARY"))
		}
	case "08":
		err = actionHint(c.message)
	case "12", "16", "17", "18", "19":
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch c.id {
			case "12":
				w.WriteHeader(404)
			case "17":
				w.Header().Set("Content-Length", "10")
			case "18":
				w.Header().Set("Content-Range", "bytes 0-2/3")
				w.WriteHeader(206)
			}
			_, _ = w.Write([]byte("abc"))
		}))
		defer srv.Close()
		old := httpClient
		httpClient = srv.Client()
		defer func() { httpClient = old }()
		if c.id == "16" {
			httpClient = &http.Client{}
		}
		f, e := os.CreateTemp(dir, "part")
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		offset := int64(0)
		if c.id == "18" {
			offset = 1
		}
		_, err = extendDownload(ctx, f, srv.URL+"?token=LEAK_CANARY", 10, offset, rate, make([]byte, 4096))
	case "14":
		err = &net.DNSError{Err: "no such host", Name: "LEAK_CANARY.invalid"}
	case "15":
		err = &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}
	case "28":
		evidence.Phase(ctx, "patch", "parse")
		var dst []int
		err = json.Unmarshal([]byte("["), &dst)
	case "31":
		evidence.Change(ctx, func(p *evidence.Patch) { p.After = "fail" })
		err = errors.New(c.message)
	case "32", "33":
		err = errors.New(c.message)
		rollback := evidence.Span(ctx, "patch", "rollback")
		if c.id == "32" {
			rollback(evidence.Step{Result: "ok"})
		} else {
			undo := errors.New("还原备份失败")
			rollback(evidence.Step{Result: "failed", Detail: undo.Error()})
			err = errors.Join(err, evidence.Capture(undo))
		}
	case "34":
		evidence.Change(ctx, func(p *evidence.Patch) { p.Count(0, 3, 1); p.Count(1, 1, 1) })
		err = errors.New(c.message)
	case "36":
		err = context.Canceled
	case "51":
		err = partialRepair("基础文件修复完成", errors.New(c.message))
	case "52":
		err = diagnosed{d.UpdateHash, errors.New(c.message)}
	default:
		err = errors.New(c.message)
	}
	if err == nil {
		t.Fatal("injection did not fail")
	}
	if c.id == "27" || c.id == "24" || c.id == "31" {
		err = evidence.WithFile(err, evidence.SHA("assets/base.bundle", strings.Repeat("a", 64), strings.Repeat("b", 64)))
	}
	if isLocAction(c.action) {
		return evidence.WrapFailure(ctx, err)
	}
	return evidence.Capture(err)
}

func runDiagnosticCase(t *testing.T, c diagnosticCase) *d.Snapshot {
	ctx, cancel := context.WithCancel(t.Context())
	dir := t.TempDir()
	p := &panel{region: regionCN, directory: dir, parent: ctx}
	p.reports = d.Open(ctx, dir, "v0.0.2", false, nil)
	defer func() { cancel(); <-p.reports.Done() }()
	op := p.beginReport(c.action)
	op.snap.Release = "v0.0.2"
	var patch evidence.Patch
	if isLocAction(c.action) {
		patch = evidence.NewPatch("cn", []string{"disc", "standing"})
	}
	ctx, op.trace = p.reports.Begin(ctx, op.snap.Event.Op, "cn", patch)
	rate := &downloadRate{}
	err := injectFailure(t, ctx, c, dir, rate)
	p.actionOutcome(c.action, err)
	s := op.finish(p, err, rate)
	if c.id == "36" {
		if s != nil || p.outcome.title != "" {
			t.Fatal("canceled action reported")
		}
		return nil
	}
	if c.id == "09" || c.id == "11" {
		if s != nil || p.outcome.title != "补丁暂不可用" || !strings.Contains(p.status, c.want) {
			t.Fatal("expected waiting", p.outcome)
		}
		return nil
	}
	if s == nil || s.Event.Record == nil {
		t.Fatal("dropped", err)
	}
	tip := playerFailure(s.Event)
	if !strings.Contains(tip, c.want) || strings.Contains(tip, "LEAK_CANARY") || p.outcome.title == "" {
		t.Fatal(tip)
	}
	rec := s.Event.Record
	if !rec.Valid() || rec.Fault == nil || rec.Steps[0].Result != "start" || rec.Steps[len(rec.Steps)-1].Result != "failed" {
		t.Fatal("lost trace")
	}
	found, stack := false, false
	for _, v := range rec.Steps {
		if v.Phase == c.stage {
			found = true
		}
	}
	for _, v := range rec.Fault.Causes {
		if len(v.Stack) > 0 {
			stack = true
		}
	}
	if !found || !stack {
		t.Fatal("missing source", rec)
	}
	bundle, e := s.Manual("", false)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := bundle.ZIP()
	if e != nil || bytes.Contains(raw, []byte("LEAK_CANARY")) || bytes.Contains(raw, []byte(dir)) {
		t.Fatal("unsafe bundle", e)
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(z.File) != 6 {
		t.Fatal(e)
	}
	for i, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		data, e := io.ReadAll(r)
		r.Close()
		if e != nil || !bytes.Equal(data, bundle[i].Content) {
			t.Fatal("readback failure")
		}
	}
	if !strings.Contains(bundle.Preview(), rec.ID) {
		t.Fatal("missing trace")
	}
	if c.id == "21" && !strings.Contains(tip, "zip: not a valid zip file") {
		t.Fatal(tip)
	}
	for id, detail := range map[string]string{"17": "中途断开", "19": "长度与清单不符", "27": "备份校验不通过", "28": "无法读取补丁", "33": "未能完成还原"} {
		if c.id == id && !strings.Contains(tip, detail) {
			t.Fatalf("inaccurate advice: %s", tip)
		}
	}
	if c.id == "33" && !strings.Contains(bundle.Preview(), "还原备份失败") {
		t.Fatal("rollback masked original")
	}
	if c.id == "34" && s.Event.Patch.Counts.Written != 1 {
		t.Fatal("lost partial success")
	}
	return s
}
func TestDiagnosticMatrix(t *testing.T) {
	for _, c := range diagnosticCases {
		t.Run(c.id, func(t *testing.T) { runDiagnosticCase(t, c) })
	}
}

func TestDiagnosticLocalConfigAndMigration(t *testing.T) {
	for _, phase := range []string{"config", "migration"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			ctx, tr := evidence.Begin(t.Context(), evidence.Patch{}, nil)
			evidence.Phase(ctx, "app", phase)
			var err error
			if phase == "config" {
				if err = os.WriteFile(filepath.Join(dir, appearanceFile), []byte("{BROKEN_CANARY"), 0600); err != nil {
					t.Fatal(err)
				}
				_, err = loadAppearance(dir)
			} else {
				err = noyabox.MigrateDataDir(ctx, filepath.Join(dir, "private_missing"), filepath.Join(dir, "current"))
			}
			if err == nil {
				t.Fatal("failure not observed")
			}
			s := localFailure(tr, evidence.Capture(err), "启动时读取本地数据失败。")
			z, err := s.Manual("", false)
			if err != nil {
				t.Fatal(err)
			}
			b, err := z.ZIP()
			if err != nil || bytes.Contains(b, []byte("private_missing")) || bytes.Contains(b, []byte("BROKEN_CANARY")) || bytes.Contains(b, []byte("issue_id")) || !bytes.Contains(b, []byte(phase)) || !bytes.Contains(b, []byte("stack")) {
				t.Fatal("unsafe or incomplete report", err)
			}
		})
	}
}
