// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const uninstallGame = "卸载游戏"

func (profile regionProfile) uninstall(ctx context.Context, root *os.Root, running func() bool, progress func(string, int, int)) (string, error) {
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
	marker, markerErr := root.ReadFile(pendingName)
	resume := markerErr == nil && string(marker) == uninstallGame
	if !resume && !errors.Is(markerErr, fs.ErrNotExist) {
		return "", errors.New("请先完成正在进行的安装或更新")
	}
	m, err := profile.localManifest(root)
	cleanupOnly := false
	if resume {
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
	for _, name := range []string{configName, manifestName, pendingName} {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "已卸载游戏。", nil
}
