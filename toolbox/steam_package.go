// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/scanner"
)

// The Steam release is Global only (https://stellasora.global/news/4896).
// It is a Steam app, unrelated to the non-Steam shortcuts in steam_vdf.go.
const (
	steamGlobalID  = "4813850"
	steamGlobalDir = "Stella Sora"
	steamEdition   = "Steam 版"
)

var openSteamApp = launchSteamApp
var errTwoGlobalInstalls = errors.New("找到了两份国际服游戏，请直接选择要导入的游戏目录。")

func steamCommon(dir string) bool {
	return strings.EqualFold(filepath.Base(dir), "common") && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "steamapps")
}

func steamGlobalPath(dir string) bool {
	dir = filepath.Clean(dir)
	return strings.EqualFold(filepath.Base(dir), steamGlobalDir) && steamCommon(filepath.Dir(dir))
}

func steamGlobalInstalled(dir string) bool {
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, name := range []string{configName, manifestName, pendingName, "xtlr.exe"} {
		if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	for _, name := range []string{"StellaSora.exe", "GameAssembly.dll", "StellaSora_Data/Plugins/x86_64/steam_api64.dll"} {
		if st, err := root.Stat(name); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return false
		}
	}
	path := filepath.Join(filepath.Dir(filepath.Dir(dir)), "appmanifest_"+steamGlobalID+".acf")
	const limit = 1 << 20
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	return err == nil && len(data) <= limit && steamGlobalManifest(data)
}

// Steam's text KeyValues file also has nested objects for depots and user
// preferences. Only the plain fields directly in AppState identify this copy.
func steamGlobalManifest(data []byte) bool {
	var s scanner.Scanner
	s.Init(bytes.NewReader(data))
	s.Mode = scanner.ScanStrings
	s.Error = func(*scanner.Scanner, string) {}
	if s.Scan() != scanner.String || s.TokenText() != `"AppState"` || s.Scan() != '{' {
		return false
	}
	fields := make(map[string]string)
	for depth := 1; depth > 0; {
		switch s.Scan() {
		case '}':
			depth--
			continue
		case scanner.String:
		default:
			return false
		}
		key := strings.ToLower(strings.Trim(s.TokenText(), `"`))
		value := s.Scan()
		if depth == 1 && (key == "appid" || key == "installdir" || key == "stateflags") {
			if _, dup := fields[key]; value != scanner.String || dup {
				return false
			}
			fields[key] = strings.Trim(s.TokenText(), `"`)
		}
		switch value {
		case '{':
			depth++
		case scanner.String:
		default:
			return false
		}
	}
	const fullyInstalled = 4
	flags, err := strconv.ParseUint(fields["stateflags"], 10, 32)
	return s.Scan() == scanner.EOF && s.ErrorCount == 0 && err == nil && flags&fullyInstalled != 0 &&
		fields["appid"] == steamGlobalID && strings.EqualFold(fields["installdir"], steamGlobalDir)
}
