package jploc

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"golang.org/x/sys/windows"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func lastMessage(log string) string {
	lines := strings.Split(strings.TrimSpace(log), "\n")
	return lines[len(lines)-1]
}

type adaptivePlan struct {
	Schema   int
	Region   string
	Client   string
	Game     string `json:"game_version"`
	Res      string `json:"res_ver"`
	Diff     int    `json:"diff_no"`
	Revision int64
	Catalog  string `json:"catalog_sha256"`
	Files    []File
}

// ReadAdaptivePlan applies the same checks at packaging and installation time.
func ReadAdaptivePlan(z *zip.Reader, p Profile) (adaptivePlan, error) {
	a := adaptivePlan{Diff: -1}
	f, err := z.Open("plan.json")
	if err != nil {
		return a, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if err != nil {
		return a, err
	}
	if len(raw) > 64<<20 {
		return a, errors.New("预发计划过大")
	}
	if err = json.Unmarshal(raw, &a); err != nil {
		return a, err
	}
	if a.Schema != 1 || "StellaSora_"+a.Region != p.GameTag || a.Diff < 0 || a.Diff > 100000 || a.Revision < 1 || len(a.Files) == 0 || !digest.MatchString(a.Catalog) || a.Client == "" || a.Game == "" || !digits.MatchString(a.Res) {
		return a, errors.New("预发计划不完整或区服错误")
	}
	seen := map[string]bool{}
	for _, f := range a.Files {
		key := strings.ToLower(f.Path)
		if err = p.ValidateRelativeTargetPath(f.Path); err != nil {
			return a, err
		}
		if seen[key] || p.ModuleFor(f.Layer) == "" || !digest.MatchString(f.OriginalSHA256) || !digest.MatchString(f.PatchedSHA256) || f.PatchedSize < 1 {
			return a, fmt.Errorf("预发计划中有无效资源 %s", f.Path)
		}
		seen[key] = true
	}
	return a, nil
}

func (a adaptivePlan) gate(s AdaptiveSnapshot, install bool) error {
	l := s.Local
	n, err := strconv.Atoi(l.DiffNo)
	if err != nil || n < a.Diff || l.ServerRevision < a.Revision || l.Tag != "StellaSora_"+a.Region ||
		l.GameVersion != a.Game || l.ClientVersion != a.Client || l.PrefsGameVersion != a.Game || l.LauncherVersion != a.Client {
		return errors.New("区服、客户端或游戏版本与本包不匹配，请检查安装目录并完成游戏内更新")
	}
	if n == a.Diff && (l.ResVer != a.Res || s.CatalogSHA256 != a.Catalog) || n > a.Diff && l.ResVer == a.Res {
		return errors.New("当前差分序号与清单不匹配，请稍后重试")
	}
	if install && s.Maintenance && n == a.Diff {
		return errors.New("当前仍为维护期预下载版本。请等末包下发或开服，在游戏内更新和校验完毕，退出游戏后再安装")
	}
	return nil
}

func fileSHA(f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func checkedZip(f *os.File, expected string) (*zip.Reader, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	h, err := fileSHA(f)
	if err != nil {
		return nil, err
	}
	if h != expected {
		return nil, evidence.WithFile(errors.New("基础包校验失败，请重新获取基础包"), evidence.SHA("", expected, h))
	}
	return zip.NewReader(f, st.Size())
}

func extractRuntime(dest string, z *zip.Reader) error {
	if err := os.Mkdir(dest, 0700); err != nil {
		return err
	}
	dir, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer dir.Close()
	remaining := int64(256 << 20)
	for _, f := range z.File {
		if !f.Mode().IsRegular() || !fs.ValidPath(f.Name) || strings.ContainsAny(f.Name, ":\\") || f.Name == "." || f.UncompressedSize64 > uint64(remaining) {
			return fmt.Errorf("运行库条目无效 %s", f.Name)
		}
		name, err := filepath.Localize(f.Name)
		if err != nil {
			return err
		}
		if err = dir.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		if err = expandFile(dir, name, f); err != nil {
			return err
		}
		remaining -= int64(f.UncompressedSize64)
	}
	return nil
}

func expandFile(root *os.Root, name string, f *zip.File) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, io.LimitReader(src, int64(f.UncompressedSize64)+1))
	closed := dst.Close()
	if err != nil {
		return err
	}
	if n != int64(f.UncompressedSize64) {
		return errors.New("运行库展开异常")
	}
	return closed
}

// The only supported extra targets are hot overrides of installation assets.
func (a adaptivePlan) checkFiles(p Profile, files []File) error {
	records := map[string]File{}
	for _, f := range files {
		if _, dup := records[f.Path]; dup {
			return fmt.Errorf("资源重名 %s", f.Path)
		}
		records[f.Path] = f
	}
	for _, f := range a.Files {
		x, ok := records[f.Path]
		if ok && x.Layer != f.Layer {
			return fmt.Errorf("资源分类不符 %s", f.Path)
		}
		delete(records, f.Path)
		if strings.Contains(f.Path, "/InstallResource/") && strings.HasSuffix(f.Path, ".unity3d") {
			hot := "Persistent_Store/AssetBundles/" + filepath.Base(f.Path)
			y, exists := records[hot]
			if exists && y.Layer != strings.Replace(f.Layer, "_install", "_persistent", 1) {
				return fmt.Errorf("热更资源分类不符 %s", hot)
			}
			// An existing hot target also appears separately in the adaptivePlan and
			// is consumed by its own iteration (plans are sorted by path).
			if exists && !containsTarget(a.Files, hot) {
				if p.GameTag == "StellaSora_CN" && ok {
					return fmt.Errorf("重复合并 %s", hot)
				}
				delete(records, hot)
				if p.GameTag == "StellaSora_CN" {
					ok = true
				}
			}
		}
		if !ok {
			return fmt.Errorf("缺少目标 %s", f.Path)
		}
	}
	if len(records) != 0 {
		return errors.New("出现预发范围以外的目标")
	}
	return nil
}

func containsTarget(files []File, path string) bool {
	for _, f := range files {
		if f.Path == path {
			return true
		}
	}
	return false
}

func readLock(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("无法锁定 %s，请完整解压补丁并关闭游戏及启动器。%w", filepath.Base(path), err)
	}
	return os.NewFile(uintptr(h), path), nil
}

func verifyPath(path, expected string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h, err := fileSHA(f)
	if err != nil {
		return err
	}
	if h != expected {
		return fmt.Errorf("文件校验失败 %s", filepath.Base(path))
	}
	return nil
}

type mergeRow struct {
	File
	Mode string `json:"mode"`
}

// A later official update may already include the exact intended edit. Such a
// file must remain unmodified. Include it in coverage checks, but never give
// the installer or the restorer ownership of it.
func validateReport(p Profile, dir, report string, writes []File) ([]File, error) {
	data, err := os.ReadFile(report)
	if err != nil {
		return nil, fmt.Errorf("无法读取安装明细 %w", err)
	}
	var rows []mergeRow
	if err = json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	pending := map[string]File{}
	for _, f := range writes {
		pending[f.Path] = f
	}
	all := make([]File, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.Path] {
			return nil, fmt.Errorf("重复合并记录 %s", row.Path)
		}
		seen[row.Path] = true
		if err = p.ValidateRelativeTargetPath(row.Path); err != nil {
			return nil, err
		}
		if row.Mode == "official" {
			if row.PatchedSHA256 != row.OriginalSHA256 || !strings.HasPrefix(row.Path, "Persistent_Store/") {
				return nil, errors.New("官方已更新资源记录异常")
			}
			if err = verifyPath(filepath.Join(dir, row.Path), row.OriginalSHA256); err != nil {
				return nil, err
			}
			all = append(all, row.File)
		} else {
			f, ok := pending[row.Path]
			if !ok || f.Layer != row.Layer || f.PatchedSHA256 != row.PatchedSHA256 || f.OriginalSHA256 != row.OriginalSHA256 {
				reason := "合并清单未包含该资源"
				file := evidence.File{Path: row.Path}
				switch {
				case !ok:
				case f.Layer != row.Layer:
					reason = fmt.Sprintf("清单模块为 %s", p.ModuleFor(f.Layer))
				case f.PatchedSHA256 != row.PatchedSHA256:
					reason = "清单与明细的补丁输出 SHA-256 不符"
					file = evidence.SHA(row.Path, f.PatchedSHA256, row.PatchedSHA256)
				default:
					reason = "清单与明细的原版资源 SHA-256 不符"
					file = evidence.SHA(row.Path, f.OriginalSHA256, row.OriginalSHA256)
				}
				e := fmt.Errorf("合并清单和安装明细不匹配，模块 %s，%s", p.ModuleFor(row.Layer), reason)
				return nil, evidence.WithFile(e, file)
			}
			all = append(all, f)
			delete(pending, row.Path)
		}
	}
	if len(pending) != 0 {
		return nil, errors.New("安装明细不完整")
	}
	return all, nil
}

func (m *Manager) prepareAdaptive(ctx context.Context, p Profile, rt *zip.Reader, resources, dir, tmp string, snap AdaptiveSnapshot, a adaptivePlan) (LocalSource, Release, error) {
	runtime := filepath.Join(tmp, "runtime")
	out := filepath.Join(tmp, "data")
	job := filepath.Join(tmp, "snapshot.json")
	s := LocalSource{Path: out, Profile: &p, ReleaseID: m.adaptiveID(snap.Local.ResVer)}
	var r Release
	evidence.Phase(ctx, "patch", "extract")
	if err := extractRuntime(runtime, rt); err != nil {
		return s, r, err
	}
	if err := os.Mkdir(out, 0700); err != nil {
		return s, r, err
	}
	details := map[string]any{"region": a.Region, "game_version": snap.Local.GameVersion, "res_ver": snap.Local.ResVer,
		"server_revision": snap.Local.ServerRevision, "local_sha256": snap.LocalSHA256}
	raw, err := json.Marshal(details)
	if err != nil {
		return s, r, err
	}
	if err = os.WriteFile(job, raw, 0600); err != nil {
		return s, r, err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(runtime, "python.exe"), "-I", "-B", "-X", "utf8", filepath.Join(runtime, "app", "runtime.py"), resources, dir, out, job)
	cmd.Dir = runtime
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	// Only the isolated, hash-pinned runtime is used. In particular, do not
	// inherit PYTHONPATH, user package paths or a search path to the game.
	for _, k := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP", "SystemDrive", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "PATH="+runtime+";"+filepath.Join(os.Getenv("SystemRoot"), "System32"))
	evidence.Phase(ctx, "patch", "rebuild")
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return s, r, ctx.Err()
		}
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() >= 0 {
			evidence.Note(ctx, evidence.Step{Level: "ERROR", Result: "failed", Metrics: map[string]int64{"exit_code": int64(cmd.ProcessState.ExitCode())}})
		}
		return s, r, evidence.Capture(fmt.Errorf("本地合并已停止，未写入游戏。%s（%w）", evidence.Clean(lastMessage(output.String())), err))
	}
	evidence.Phase(ctx, "patch", "merge")
	r, err = s.Load(ctx)
	if err != nil {
		return s, r, err
	}
	if r.Manifest.ResVer != snap.Local.ResVer || r.Manifest.GameVersion != a.Game || r.Manifest.ServerRevision != snap.Local.ServerRevision {
		return s, r, errors.New("生成清单的版本不匹配")
	}
	all, err := validateReport(p, dir, filepath.Join(out, "merge.json"), r.Manifest.Files)
	if err != nil {
		return s, r, err
	}
	if err = a.checkFiles(p, all); err != nil {
		return s, r, err
	}
	for _, f := range r.Manifest.Files {
		if err = ctx.Err(); err != nil {
			return s, r, err
		}
		if err = verifyPath(filepath.Join(out, "payload", f.Path), f.PatchedSHA256); err != nil {
			return s, r, err
		}
	}
	return s, r, nil
}
