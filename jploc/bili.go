// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package jploc

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	biliChannelTag = "xtlr_bilibili"
	biliAppInfo    = "xtlr_Data/app.info"
	biliPackage    = "pc_package_info.txt"
	biliConfig     = "StellaSora_config.ini"
)

// BiliUncensorProfile uses CN assets and the CN version service. Only the
// installation-specific state, generated releases and backups are separate.
func BiliUncensorProfile() Profile {
	p := CNUncensorProfile()
	p.bili = true
	p.Namespace = "cnuncensor-bili"
	p.StagePrefix = ".cnuncensor-bili-"
	return p
}

func readPackageInfo(root *os.Root, name string) (string, error) {
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	const limit = 16 << 10
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if len(b) > limit {
		return "", errors.New("游戏配置文件过大")
	}
	return strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff")), nil
}

// IsBiliApp identifies the Bilibili channel even during an incomplete repair.
func IsBiliApp(root *os.Root) bool {
	app, err := readPackageInfo(root, biliAppInfo)
	return err == nil && strings.ReplaceAll(app, "\r\n", "\n") == "RoamingStar\n"+biliChannelTag
}

var biliVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(\.[0-9]+)?$`)

// BiliVersion identifies the game itself, not the launcher in its parent.
// The executable name alone cannot distinguish this package from CN official.
func BiliVersion(root *os.Root) (string, error) {
	if !IsBiliApp(root) {
		return "", errors.New("请选择包含 B 服客户端的游戏目录")
	}
	if f, err := root.Stat("xtlr.exe"); err != nil || !f.Mode().IsRegular() {
		return "", errors.New("B 服游戏程序 xtlr.exe 缺失")
	}
	if _, err := root.Lstat("game-launcher-config.json"); !os.IsNotExist(err) {
		return "", errors.New("B 服目录中存在其他区服的启动器配置")
	}
	if err := BiliUncensorProfile().checkChannel(root); err != nil {
		return "", err
	}
	var pkg struct {
		Version string `json:"game_version"`
	}
	raw, err := readPackageInfo(root, biliPackage)
	if os.IsNotExist(err) {
		raw, err = readPackageInfo(root, biliConfig)
		if err != nil {
			return "", err
		}
		inGame := false
		for line := range strings.SplitSeq(raw, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				inGame = strings.EqualFold(line, "[GAME]")
			} else if k, v, ok := strings.Cut(line, "="); inGame && ok && strings.EqualFold(strings.TrimSpace(k), "gameversion") {
				pkg.Version = strings.TrimSpace(v)
				break
			}
		}
	} else if err != nil {
		return "", err
	} else if err = json.Unmarshal([]byte(raw), &pkg); err != nil {
		return "", err
	}
	if !biliVersionPattern.MatchString(pkg.Version) {
		return "", errors.New("B 服游戏版本无效")
	}
	return pkg.Version, nil
}

func (p Profile) metadataFiles(dir string) []string {
	files := []string{"prefs.dat", "Persistent_Store/ss_win.mani"}
	if !p.bili {
		return append(files, "game-launcher-config.json")
	}
	versionFile := biliPackage
	if _, err := os.Lstat(filepath.Join(dir, versionFile)); os.IsNotExist(err) {
		versionFile = biliConfig
	}
	return append(files, biliAppInfo, versionFile)
}
