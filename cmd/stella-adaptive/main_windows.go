//go:build windows

package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/stellasora-cafe/noyabox/jploc"
)

func profile() (jploc.Profile, string, error) {
	var p jploc.Profile
	var title string
	switch region {
	case "JP":
		p, title = jploc.JPProfile(), "日服中文汉化"
	case "CN":
		p, title = jploc.CNUncensorProfile(), "国服反和谐"
	default:
		return p, "", errors.New("尚未绑定区服和资源，请使用完整预发包")
	}
	p.DefaultBaseURL = ""
	return p, title, nil
}

func main() {
	action := flag.String("action", "", "check 预检 | apply 安装 | verify 验证 | restore 还原")
	game := flag.String("game", "", "游戏主程序所在目录")
	flag.Parse()
	p, title, err := profile()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Printf("\n  星塔旅人  ·  %s  |  自适应补丁\n\n", title)
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := 0
	if *action != "" {
		if *game == "" || flag.NArg() != 0 {
			err = errors.New("命令行模式请指定 -game 和 -action")
		} else {
			err = run(ctx, p, filepath.Dir(exe), cleanInput(*game, p.Executable), *action)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "操作未完成。", err)
			code = 1
		}
	} else {
		interactive(ctx, p, filepath.Dir(exe), *game)
	}
	stop()
	os.Exit(code)
}

func cleanInput(s, exe string) string {
	d := strings.Trim(strings.TrimSpace(s), "\"")
	if strings.EqualFold(filepath.Base(d), exe) {
		return filepath.Dir(d)
	}
	return d
}

func interactive(ctx context.Context, p jploc.Profile, base, dir string) {
	in := bufio.NewReader(os.Stdin)
	ask := func(msg string) (string, error) {
		fmt.Print(msg)
		line, err := in.ReadString('\n')
		if err == io.EOF && line != "" {
			err = nil
		}
		return strings.TrimSpace(line), err
	}
	fmt.Println("先还原旧补丁，再完成游戏内的最后一次更新和校验。")
	fmt.Println("安装和还原前请退出游戏、启动器及其他补丁工具。")
	fmt.Println("本程序不启动游戏。安装和预检仅联网核对官方版本。\n ")
	for ctx.Err() == nil {
		if dir == "" {
			line, err := ask("按回车选择 " + p.Executable + "，或粘贴游戏目录（输入 0 退出）\n> ")
			if err != nil || line == "0" {
				return
			}
			if line == "" {
				dir, err = pickGame(p.Executable)
				if err != nil {
					fmt.Println(err)
				}
			} else {
				dir = cleanInput(line, p.Executable)
			}
			if dir == "" {
				continue
			}
		}
		fmt.Printf("\n  %s\n\n", dir)
		fmt.Println("  1  安装补丁        2  仅预检")
		fmt.Println("  3  验证已安装补丁  4  还原原件")
		fmt.Println("  5  重新选择目录    0  退出")
		line, err := ask("\n> ")
		if err != nil || line == "0" {
			return
		}
		if line == "5" {
			dir = ""
			continue
		}
		action := map[string]string{"1": "apply", "2": "check", "3": "verify", "4": "restore"}[line]
		if action == "" {
			continue
		}
		if action == "restore" {
			yes, err := ask("将从本工具的备份还原游戏资源，输入 Y 继续 > ")
			if err != nil {
				return
			}
			if !strings.EqualFold(yes, "y") {
				continue
			}
		}
		if err = run(ctx, p, base, dir, action); err != nil {
			fmt.Println("\n操作未完成。", err)
		}
	}
}

func checkLive(ctx context.Context, p jploc.Profile, dir string) (jploc.AdaptiveSnapshot, error) {
	limit, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return p.CheckAdaptiveCatalog(limit, dir)
}

func run(ctx context.Context, p jploc.Profile, base, dir, action string) error {
	switch action {
	case "check", "apply", "restore", "verify":
	default:
		return fmt.Errorf("未知操作 %q", action)
	}
	dir, err := p.StoppedGame(dir)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(dir))))[:20]
	release, err := unique(key)
	if err != nil {
		return err
	}
	defer release()
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	store := filepath.Join(cache, "StellaSoraCafe", "Adaptive", key)
	if !filepath.IsAbs(store) || within(dir, store) || within(store, dir) {
		return errors.New("备份目录与游戏目录必须独立")
	}
	m := jploc.NewManagerWithProfile(store, p)
	if action == "restore" || action == "verify" {
		return offline(ctx, m, dir, action)
	}
	for _, name := range []string{"prefs.dat", "game-launcher-config.json", "Persistent_Store/ss_win.mani"} {
		f, err := readLock(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		defer f.Close()
	}
	fmt.Println("正在核对官方资源版本…")
	snap, err := checkLive(ctx, p, dir)
	if err != nil {
		return err
	}
	fmt.Printf("游戏 %s  资源 %s  差分 %s  修订 %d\n", snap.Local.GameVersion, snap.Local.ResVer, snap.Local.DiffNo, snap.Local.ServerRevision)
	return process(ctx, m, p, base, dir, action, snap)
}

func within(root, child string) bool {
	name, err := filepath.Rel(root, child)
	return err == nil && filepath.IsLocal(name)
}

func installed(s jploc.InstallStatus) error {
	if len(s.State.Files) == 0 {
		return errors.New("此目录没有本工具的安装记录")
	}
	if s.Local.ResVer != s.State.ResVer || s.Local.GameVersion != s.State.GameVersion || s.Local.Tag != "StellaSora_"+region {
		return errors.New("本地版本已变化，请勿将旧备份覆盖到新版本。请用官方修复恢复原件")
	}
	if !s.BackupComplete {
		return errors.New("备份不完整或资源有外部修改，请勿强制覆盖")
	}
	for rel := range s.State.Files {
		if s.Files[rel] != "patched" {
			return fmt.Errorf("已安装资源有变化 %s", rel)
		}
	}
	return nil
}

func offline(ctx context.Context, m *jploc.Manager, dir, action string) error {
	fmt.Println("正在核对安装记录与备份…")
	s, err := m.Inspect(dir)
	if err != nil {
		return err
	}
	if action == "verify" {
		if err = installed(s); err != nil {
			return err
		}
		if s.State.ReleaseID != releaseID(s.Local.ResVer) {
			return errors.New("此目录安装的是其他版本的补丁")
		}
		p, _, err := profile()
		if err != nil {
			return err
		}
		if _, err = validateReport(p, dir, filepath.Join(m.DataDir, s.State.ReleaseID+".json"), installedFiles(s)); err != nil {
			return err
		}
		fmt.Printf("验证通过。%d 个目标及其原始备份完整，资源版本 %s。\n", len(s.State.Files), s.State.ResVer)
		return nil
	}
	if len(s.State.Files) == 0 {
		if s.HasPatchedFiles {
			return errors.New("没有可验证的原件备份，请用原安装工具还原")
		}
		fmt.Println("此目录没有本工具需要还原的资源。")
		return nil
	}
	if s.Local.ResVer != s.State.ResVer || s.Local.GameVersion != s.State.GameVersion || s.Local.Tag != "StellaSora_"+region {
		return errors.New("资源版本已变化，未使用旧备份。请用官方修复恢复原件")
	}
	result, err := m.Restore(ctx, dir)
	if err != nil {
		return err
	}
	for rel, rec := range s.State.Files {
		if err = verifyPath(filepath.Join(dir, rel), rec.OriginalSHA256); err != nil {
			return err
		}
	}
	fmt.Printf("已还原 %d 个文件，原件全部核对通过。\n", result.Changed)
	return nil
}

func releaseID(res string) string {
	return "adaptive-" + region + "-" + res + "-" + resourcesHash[:min(16, len(resourcesHash))] + "-" + runtimeHash[:min(8, len(runtimeHash))]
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
