package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/stellasora-cafe/noyabox/jploc"
)

func process(ctx context.Context, m *jploc.Manager, p jploc.Profile, base, dir, action string, snap jploc.AdaptiveSnapshot) error {
	fmt.Println("正在核对安装包完整性…")
	resources, err := readLock(filepath.Join(base, "resources.pack"))
	if err != nil {
		return err
	}
	defer resources.Close()
	engine, err := readLock(filepath.Join(base, "runtime.pack"))
	if err != nil {
		return err
	}
	defer engine.Close()
	z, err := checkedZip(resources, resourcesHash)
	if err != nil {
		return err
	}
	rt, err := checkedZip(engine, runtimeHash)
	if err != nil {
		return err
	}
	a, err := readPlan(z, p)
	if err != nil {
		return err
	}
	if err = a.gate(snap, action == "apply"); err != nil {
		return err
	}
	if snap.Maintenance && a.gate(snap, true) != nil {
		fmt.Println("当前为预下载阶段。本次只进行预检，末包更新和校验完成后才能安装。")
	}
	if action == "apply" {
		status, err := m.Inspect(dir)
		if err != nil {
			return err
		}
		if status.HasPatchedFiles {
			if err = installed(status); err != nil {
				return err
			}
			if status.State.ReleaseID != releaseID(snap.Local.ResVer) {
				return errors.New("检测到其他已安装补丁，请先用原工具还原")
			}
			files, err := validateReport(p, dir, filepath.Join(m.DataDir, status.State.ReleaseID+".json"), installedFiles(status))
			if err != nil {
				return err
			}
			if err = a.checkFiles(p, files); err != nil {
				return err
			}
			fmt.Printf("本包已安装，%d 个目标和备份均已验证。无需重复安装。\n", len(files))
			return nil
		}
	}
	if err = os.MkdirAll(m.DataDir, 0700); err != nil {
		return err
	}
	size := uint64(0)
	for _, f := range a.Files {
		size += uint64(f.PatchedSize)
	}
	space := size + (384 << 20)
	if action == "apply" {
		space += size * 2
		if strings.EqualFold(filepath.VolumeName(m.DataDir), filepath.VolumeName(dir)) {
			space += size * 2
		}
		if err = checkSpace(dir, size*2+(256<<20)); err != nil {
			return err
		}
	}
	if err = checkSpace(m.DataDir, space); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(m.DataDir, "prepare-")
	if err != nil {
		return err
	}
	defer cleanupStage(m.DataDir, tmp)
	source, rel, err := prepare(ctx, p, rt, resources.Name(), dir, tmp, snap, a)
	if err != nil {
		return err
	}
	if action == "check" {
		fmt.Printf("预检通过。%d 个资源可在当前版本生成，本次未写入游戏。\n", len(rel.Manifest.Files))
		return nil
	}
	fmt.Println("正在再次确认官方清单…")
	last, err := checkLive(ctx, p, dir)
	if err != nil {
		return err
	}
	if last.Local != snap.Local || last.LocalSHA256 != snap.LocalSHA256 {
		return errors.New("准备期间官方或本地资源已变化，请完成更新再试")
	}
	if err = a.gate(last, true); err != nil {
		return err
	}
	return commit(ctx, m, p, dir, source, rel)
}

func cleanupStage(parent, dir string) {
	if filepath.Dir(dir) != parent || !strings.HasPrefix(filepath.Base(dir), "prepare-") || !within(parent, dir) {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintln(os.Stderr, "请在退出后清理临时目录", dir, err)
	}
}

func prepare(ctx context.Context, p jploc.Profile, rt *zip.Reader, resources, dir, tmp string, snap jploc.AdaptiveSnapshot, a plan) (jploc.LocalSource, jploc.Release, error) {
	runtime := filepath.Join(tmp, "runtime")
	out := filepath.Join(tmp, "data")
	job := filepath.Join(tmp, "snapshot.json")
	s := jploc.LocalSource{Path: out, Profile: &p, ReleaseID: releaseID(snap.Local.ResVer)}
	var r jploc.Release
	if err := extractRuntime(runtime, rt); err != nil {
		return s, r, err
	}
	if err := os.Mkdir(out, 0700); err != nil {
		return s, r, err
	}
	details := map[string]any{"region": region, "game_version": snap.Local.GameVersion, "res_ver": snap.Local.ResVer,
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
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Only the isolated, hash-pinned runtime is used. In particular, do not
	// inherit PYTHONPATH, user package paths or a search path to the game.
	for _, k := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP", "SystemDrive", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS"} {
		if v := os.Getenv(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "PATH="+runtime+";"+filepath.Join(os.Getenv("SystemRoot"), "System32"))
	if err = cmd.Run(); err != nil {
		return s, r, fmt.Errorf("本地合并已停止，未写入游戏。%w", err)
	}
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

func commit(ctx context.Context, m *jploc.Manager, p jploc.Profile, dir string, s jploc.LocalSource, r jploc.Release) error {
	var modules []string
	for _, x := range p.Modules {
		modules = append(modules, x.ID)
	}
	fmt.Println("正在备份原件并安装，请保持游戏和启动器关闭…")
	if err := storeReport(m.DataDir, s.Path, r.ID); err != nil {
		return err
	}
	result, err := m.Apply(ctx, jploc.ApplyRequest{GameDir: dir, Source: s, Modules: modules})
	if err != nil {
		return err
	}
	status, err := m.Inspect(dir)
	if err != nil {
		return err
	}
	if err = installed(status); err != nil {
		return err
	}
	if len(status.State.Files) != len(r.Manifest.Files) || status.State.ReleaseID != r.ID {
		return errors.New("已安装文件数或版本与本次计划不匹配，请先还原")
	}
	for _, f := range r.Manifest.Files {
		if status.State.Files[f.Path].File != f {
			return fmt.Errorf("安装记录不一致 %s", f.Path)
		}
	}
	if _, err = validateReport(p, dir, filepath.Join(m.DataDir, r.ID+".json"), r.Manifest.Files); err != nil {
		return err
	}
	fmt.Printf("安装完成。已写入 %d 个文件，%d 个目标和备份均验证通过。\n", result.Changed, len(r.Manifest.Files))
	fmt.Println("原件备份保存在", m.BackupRoot())
	fmt.Println("下次官方更新前，请用本工具还原。")
	return nil
}
