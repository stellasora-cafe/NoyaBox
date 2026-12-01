// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/scanner"
)

func recentAccount(data []byte) string {
	var s scanner.Scanner
	s.Init(strings.NewReader(string(data)))
	s.Mode = scanner.ScanStrings | scanner.ScanIdents | scanner.ScanInts | scanner.ScanComments | scanner.SkipComments
	s.Error = func(*scanner.Scanner, string) {}
	next := func() string {
		t := s.Scan()
		if t == scanner.EOF {
			return ""
		}
		return s.TokenText()
	}
	val := func(s string) string { return strings.Trim(s, "\"") }
	if !strings.EqualFold(val(next()), "users") || next() != "{" {
		return ""
	}
	var account string
	for {
		tok := next()
		if tok == "}" {
			break
		}
		id, err := strconv.ParseUint(val(tok), 10, 64)
		if tok == "" || next() != "{" {
			return ""
		}
		recent := false
		for {
			key := next()
			if key == "}" {
				break
			}
			v := next()
			if key == "" || v == "" {
				return ""
			}
			if strings.EqualFold(val(key), "MostRecent") {
				recent = val(v) == "1"
			}
		}
		const base = 76561197960265728
		if err == nil && recent && id > base && id-base <= 1<<32-1 {
			if account != "" {
				return ""
			}
			account = strconv.FormatUint(id-base, 10)
		}
	}
	if next() != "" {
		return ""
	}
	return account
}

func steamUser(root string, activeUser uint32) (string, error) {
	users := filepath.Join(root, "userdata")
	if activeUser != 0 {
		return filepath.Join(users, strconv.FormatUint(uint64(activeUser), 10)), nil
	}
	data, _ := os.ReadFile(filepath.Join(root, "config", "loginusers.vdf"))
	if id := recentAccount(data); id != "" {
		return filepath.Join(users, id), nil
	}
	entries, err := os.ReadDir(users)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var account string
	for _, e := range entries {
		id, err := strconv.ParseUint(e.Name(), 10, 32)
		if !e.IsDir() || err != nil || id == 0 {
			continue
		}
		if account != "" {
			return "", errors.New("发现多个 Steam 账号，请先登录目标 Steam 账号后重试")
		}
		account = e.Name()
	}
	if account == "" {
		return "", errors.New("请先登录目标 Steam 账号后重试")
	}
	return filepath.Join(users, account), nil
}

func readLaunchMode(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "stella-launch-mode"))
	if string(b) == "steam" {
		return "steam"
	}
	return "direct"
}

func saveLaunchMode(dir, mode string) error {
	return os.WriteFile(filepath.Join(dir, "stella-launch-mode"), []byte(mode), 0600)
}

func launchModeLabel(mode string) string {
	if mode == "steam" {
		return "从 Steam 启动"
	}
	return "直接启动"
}
