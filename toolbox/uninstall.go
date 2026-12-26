// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const uninstallGame = "卸载游戏"
const discardDownload = "清除未完成的下载"

func (profile regionProfile) checkUninstallTarget(ctx context.Context, root *os.Root, running func() bool) (string, error) {
	if profile.api == "" {
		return "", errors.New("无效的游戏区服")
	}
	path := root.Name()
	if !filepath.IsAbs(path) {
		return "", errors.New("请选择游戏安装目录的绝对路径")
	}
	directory, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if filepath.Dir(directory) == directory {
		return "", errors.New("请选择磁盘根目录内的游戏安装目录")
	}
	if profile.otherInstallTag(filepath.Base(filepath.Clean(path))) || profile.otherInstallTag(filepath.Base(directory)) {
		return "", errors.New("游戏目录名称与所选区服不匹配")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if running() {
		return "", errors.New("星塔旅人正在运行，请关闭游戏后再卸载。")
	}
	return directory, nil
}

// Before download snapshots were introduced, only the install marker and
// individual .part files were kept. Ask for metadata only, never game data.
func (profile regionProfile) pausedManifest(ctx context.Context, root *os.Root) (manifest, error) {
	m, err := profile.readManifest(root, downloadManifest)
	if !errors.Is(err, fs.ErrNotExist) {
		return m, err
	}
	game, err := profile.latestGame(ctx)
	if err != nil {
		return manifest{}, err
	}
	m, _, err = profile.officialManifest(ctx, game.Version, game.Basis)
	return m, err
}

func checkPausedInstall(root *os.Root) error {
	marker, err := root.ReadFile(pendingName)
	if err != nil || string(marker) != installGame {
		return errors.New("下载状态已变化，请重新选择游戏")
	}
	// A finished copy must never be removed under the partial-download prompt.
	for _, name := range []string{configName, manifestName} {
		if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return errors.New("目录中已有游戏安装信息，请先完成安装")
		}
	}
	return nil
}

func (profile regionProfile) removeDownload(ctx context.Context, root *os.Root, running func() bool, progress func(string, int, int)) (string, error) {
	directory, err := profile.checkUninstallTarget(ctx, root, running)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Base(filepath.Clean(root.Name())), profile.tag) || !strings.EqualFold(filepath.Base(directory), profile.tag) {
		return "", errors.New("请选择对应区服的下载目录")
	}
	if err := checkPausedInstall(root); err != nil {
		return "", err
	}
	m, err := profile.pausedManifest(ctx, root)
	if err != nil {
		return "", fmt.Errorf("无法核对%s下载清单，已保留下载进度：%w", profile.label, err)
	}
	// Recheck after the potential network round trip and during long cleanups.
	var lastCheck time.Time
	partDirs := map[string]bool{downloadsDir: true}
	var verifier fileVerifier
	for i, f := range m.Files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if time.Since(lastCheck) >= time.Second {
			if err := checkPausedInstall(root); err != nil {
				return "", err
			}
			if running() {
				return "", errors.New("星塔旅人正在运行，请关闭游戏后重试。")
			}
			lastCheck = time.Now()
		}
		part := f.partialName()
		for dir := filepath.Dir(part); dir != "." && !partDirs[dir]; dir = filepath.Dir(dir) {
			partDirs[dir] = true
		}
		// Match the contents of completed files and the exact part names.
		for _, name := range []string{filepath.FromSlash(f.name()), part} {
			info, err := root.Lstat(name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", err
			}
			if !info.Mode().IsRegular() || info.Size() > f.Size {
				continue
			}
			if name != part {
				match, err := verifier.check(ctx, root, f, true)
				if err != nil {
					return "", err
				}
				if !match {
					continue
				}
			}
			if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
		}
		progress("正在清除下载", i+1, len(m.Files))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := checkPausedInstall(root); err != nil {
		return "", err
	}
	if err := root.Remove(downloadManifest); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// Children first. Remove only empty staging directories, never the game
	// folder or unlisted files that happen to be next to the downloads.
	for _, dir := range slices.Backward(slices.Sorted(maps.Keys(partDirs))) {
		if info, err := root.Lstat(dir); err == nil && info.IsDir() {
			_ = root.Remove(dir)
		}
	}
	if err := root.Remove(pendingName); err != nil {
		return "", err
	}
	return "已清除未完成的下载。", nil
}

func (profile regionProfile) uninstall(ctx context.Context, root *os.Root, running func() bool, progress func(string, int, int)) (string, error) {
	directory, err := profile.checkUninstallTarget(ctx, root, running)
	if err != nil {
		return "", err
	}
	path := root.Name()
	marker, markerErr := root.ReadFile(pendingName)
	resume := markerErr == nil && string(marker) == uninstallGame
	if !resume && !errors.Is(markerErr, fs.ErrNotExist) {
		return "", errors.New("请先完成正在进行的安装或更新")
	}
	m, err := profile.localManifest(root)
	cleanupOnly := false
	if profile.id == regionBili {
		if _, e := profile.matchingInstallMetadata(root); e != nil {
			return "", e
		}
		if resume {
			m, err = profile.savedManifest(root)
			if errors.Is(err, fs.ErrNotExist) {
				return "已卸载游戏。", root.Remove(pendingName)
			}
		} else if err == nil && len(m.Files) == 0 {
			m, _, err = profile.biliManifest(ctx, m.Version, "")
			if err == nil {
				if running() {
					return "", errors.New("请先关闭游戏")
				}
				if current, e := profile.localManifest(root); e != nil || current.Version != m.Version {
					return "", errors.New("B服游戏目录已变化，请重新检查")
				}
				err = m.save(root, manifestName)
			}
		}
	} else if resume {
		if _, configErr := root.Lstat(configName); errors.Is(configErr, fs.ErrNotExist) {
			// The config is removed only after all listed files are gone.
			// A partially cleaned install can finish without removing game files.
			cleanupOnly = true
			m, err = profile.savedManifest(root)
			if errors.Is(err, fs.ErrNotExist) && strings.EqualFold(filepath.Base(path), profile.tag) &&
				strings.EqualFold(filepath.Base(directory), profile.tag) {
				if _, manifestErr := root.Lstat(manifestName); errors.Is(manifestErr, fs.ErrNotExist) {
					return "已卸载游戏。", root.Remove(pendingName)
				}
			}
		}
	}
	if err != nil {
		return "", fmt.Errorf("需要有效的游戏清单才能卸载：%w", err)
	}
	if !resume {
		if err := root.WriteFile(pendingName, []byte(uninstallGame), 0600); err != nil {
			return "", err
		}
	}

	lastCheck := time.Now()
	for index, f := range m.Files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if time.Since(lastCheck) >= time.Second {
			if running() {
				return "", errors.New("星塔旅人正在运行，请关闭游戏后继续卸载。")
			}
			lastCheck = time.Now()
		}
		name := filepath.FromSlash(f.name())
		info, err := root.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return "", err
		case cleanupOnly:
			return "", errors.New("游戏配置缺失，无法继续卸载游戏文件")
		case !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0:
			return "", fmt.Errorf("清单中的游戏文件已被替换为非文件项：%s", name)
		default:
			if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
		}
		progress("正在卸载游戏", index+1, len(m.Files))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	names := []string{configName, manifestName, pendingName}
	if profile.id == regionBili {
		names = names[1:]
	}
	for _, name := range names {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "已卸载游戏。", nil
}
