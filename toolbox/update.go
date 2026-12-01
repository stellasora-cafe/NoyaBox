// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
)

const toolboxModule = "github.com/stellasora-cafe/ss-cafe-tool"

// Release builds can set this with -ldflags "-X github.com/stellasora-cafe/ss-cafe-tool/toolbox.buildVersion=v1.2.3".
var buildVersion string

var stableTag = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func currentToolboxVersion() string {
	if buildVersion != "" {
		return buildVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path == toolboxModule {
		return info.Main.Version
	}
	return ""
}

func checkToolboxUpdate(ctx context.Context, local string) (string, string) {
	var release struct {
		Tag string `json:"tag_name"`
	}
	err := getJSON(ctx, "https://api.github.com/repos/stellasora-cafe/ss-cafe-tool/releases/latest", "", &release)
	if err != nil {
		return "工具箱：无法获取 GitHub 发布信息。", ""
	}
	return toolboxReleaseStatus(local, release.Tag)
}

func toolboxReleaseStatus(local, tag string) (string, string) {
	if !stableTag.MatchString(tag) {
		return "工具箱：发布版本号格式无效。", ""
	}
	page := "https://" + toolboxModule + "/releases/tag/" + url.PathEscape(tag)
	if !stableTag.MatchString(local) {
		return "工具箱：当前为开发构建，最新发布版本 " + tag, page
	}
	if newerVersion(strings.TrimPrefix(tag, "v"), strings.TrimPrefix(local, "v")) {
		return "工具箱：可从 " + local + " 更新至 " + tag, page
	}
	return "工具箱：当前 " + local + "，暂无更新。", ""
}

func newerVersion(candidate, current string) bool {
	if candidate == "" || current == "" {
		return false
	}
	a, b := strings.Split(candidate, "."), strings.Split(current, ".")
	order := 0
	for i := range max(len(a), len(b)) {
		x, y := 0, 0
		var err error
		if i < len(a) {
			x, err = strconv.Atoi(a[i])
			if err != nil || x < 0 {
				return false
			}
		}
		if i < len(b) {
			y, err = strconv.Atoi(b[i])
			if err != nil || y < 0 {
				return false
			}
		}
		if order == 0 {
			order = x - y
		}
	}
	return order > 0
}

// Keep existing files whose official contents have not changed across releases.
// This preserves local patches to unchanged assets during a normal update.
func updateFiles(root *os.Root, previous, next manifest) ([]gameFile, error) {
	old := make(map[string]gameFile, len(previous.Files))
	for _, f := range previous.Files {
		old[strings.ToLower(f.name())] = f
	}
	var files []gameFile
	for _, f := range next.Files {
		last := old[strings.ToLower(f.name())]
		if last.Hash == f.Hash && last.Size == f.Size {
			info, err := root.Stat(filepath.FromSlash(f.name()))
			if err == nil && info.Mode().IsRegular() {
				continue
			}
			if err != nil && !os.IsNotExist(err) {
				return nil, &fs.PathError{Op: "检查游戏文件", Path: f.Path, Err: err}
			}
		}
		files = append(files, f)
	}
	return files, nil
}
