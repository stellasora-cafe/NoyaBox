// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/stellasora-cafe/noyabox"
	"github.com/stellasora-cafe/noyabox/toolbox"
)

const instanceStateName = ".stella-instance-state"

func main() {
	dataDir, launchOnOpen, region, protected, fromSteam, err := parseLauncherArgs(flag.CommandLine, os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	if err := run(dataDir, launchOnOpen, region, protected, fromSteam); err != nil {
		log.Fatal(err)
	}
}

func parseLauncherArgs(flags *flag.FlagSet, args []string) (string, bool, string, bool, bool, error) {
	dataDir := flags.String("data-dir", "", "工具箱数据目录")
	launch := flags.Bool("launch-game", false, "打开工具箱并启动游戏")
	const choices = "cn / bili / tw / jp / intl / kr，国际服也可用 en"
	region := flags.String("region", "", "游戏区服（"+choices+"）")
	protected := flags.Bool("launch-protected", false, "启动游戏并检查补丁热更（仅国服官服、B服、日服）")
	fromSteam := flags.Bool("from-steam", false, "由 Steam 快捷方式拉起（保留 Steam 覆盖层）")
	err := flags.Parse(args)
	if *protected || *fromSteam {
		*launch = true
	}
	if *region == "en" {
		*region = "intl"
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "region" && !toolbox.ValidRegion(*region) {
			err = errors.New("区服必须为 " + choices)
		}
	})
	if err == nil && *launch && *region == "" {
		*region = "cn"
	}
	return *dataDir, *launch, *region, *protected, *fromSteam, err
}

func resolveDataDir(dataDir, workingDir string) (string, error) {
	if dataDir == "" {
		executable, err := os.Executable()
		if err != nil {
			return "", err
		}
		return noyabox.DefaultDataDir(executable)
	} else if workingDir != "" && filepath.VolumeName(dataDir) == "" && !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(workingDir, dataDir)
	}
	return filepath.Abs(dataDir)
}

func readInstanceState(dataDir string) (pid int, underSteam bool) {
	raw, err := os.ReadFile(filepath.Join(dataDir, instanceStateName))
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0, false
	}
	pid, _ = strconv.Atoi(fields[0])
	return pid, fields[1] == "steam"
}

func writeInstanceState(dataDir string, underSteam bool) func() {
	mode := "direct"
	if underSteam {
		mode = "steam"
	}
	path := filepath.Join(dataDir, instanceStateName)
	content := fmt.Sprintf("%d %s", os.Getpid(), mode)
	_ = os.WriteFile(path, []byte(content), 0600)
	return func() {
		if raw, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(raw)) == content {
			_ = os.Remove(path)
		}
	}
}

func run(dataDir string, launchOnOpen bool, region string, protected, fromSteam bool) error {
	if runtime.GOOS != "windows" {
		return errors.New(noyabox.NameZH + "仅支持 Windows")
	}
	if fromSteam {
		toolbox.DetachConsole()
	}
	dataDir, err := resolveDataDir(dataDir, "")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	if fromSteam && toolbox.TryHeadlessSteamLaunch(context.Background(), dataDir, region, protected) {
		return nil
	}

	mygo.App.SetLanguages("zh-CN")
	mygo.App.SetPath(mygo.PathUserData, dataDir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	underSteam := toolbox.LaunchedBySteam()
	var window *mygo.Window
	var showAlert func(string, string)
	var requestGameLaunch func(string, bool, bool)
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		requestedDir, launch, region, protected, secondFromSteam, err := parseLauncherArgs(flag.NewFlagSet(noyabox.ID, flag.ContinueOnError), args)
		mygo.App.WhenReady(func() {
			if window == nil || window.IsDestroyed() {
				return
			}
			// If a Steam-hosted launch arrives while this toolbox was started
			// outside Steam, close this window so the Steam-hosted process takes
			// over and passes Steam's Shift+Tab overlay directly to the game.
			if secondFromSteam && !underSteam && err == nil {
				requestedResolved, resolveErr := resolveDataDir(requestedDir, workingDir)
				current, currentErr := os.Stat(dataDir)
				requested, requestedErr := os.Stat(requestedResolved)
				if resolveErr == nil && currentErr == nil && requestedErr == nil && os.SameFile(current, requested) {
					window.Close()
					return
				}
			}
			if window.IsMinimized() {
				window.Restore()
			}
			window.Show()
			window.Focus()
			if err != nil || (!launch && region == "") {
				return
			}
			requestedDir, err := resolveDataDir(requestedDir, workingDir)
			current, currentErr := os.Stat(dataDir)
			requested, requestedErr := os.Stat(requestedDir)
			if err != nil || currentErr != nil || requestedErr != nil || !os.SameFile(current, requested) {
				showAlert("无法从快捷方式启动", "工具箱正在使用另一个数据目录。请关闭当前窗口，再打开快捷方式。")
				return
			}
			requestGameLaunch(region, launch, protected)
		})
	})
	// MyGo keys the lock by app name. Keep sharing it with older launchers
	// that can still be started by a desktop or Steam shortcut.
	mygo.App.SetName("星塔工具箱")
	if !mygo.App.RequestSingleInstanceLock() {
		// When launched from Steam while a non-Steam toolbox was open, wait
		// briefly for it to yield the single-instance lock so we remain inside
		// Steam's process tree and preserve Shift+Tab overlay.
		if fromSteam && underSteam {
			if pid, holderSteam := readInstanceState(dataDir); pid > 0 && pid != os.Getpid() && !holderSteam {
				if toolbox.WaitForPIDExit(pid, 3*time.Second) && mygo.App.RequestSingleInstanceLock() {
					goto acquired
				}
			}
		}
		return nil
	}
acquired:
	mygo.App.SetName(noyabox.NameZH)
	clearInstanceState := writeInstanceState(dataDir, underSteam)
	defer clearInstanceState()

	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	mygo.App.WhenReady(func() {
		window, requestGameLaunch, showAlert = toolbox.OpenLauncherWithAlerts(ctx, dataDir, toolboxTheme, launchOnOpen, region, protected)
	})
	return mygo.App.Run()
}

func toolboxTheme(dark bool) *ui.Theme {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
		t.Background, t.Text, t.TextMuted = s.Hex("#191919"), s.Hex("#F5F5F5"), s.Hex("#CACACA")
		t.Surface, t.SurfaceHover, t.SurfacePressed = s.Hex("#303030"), s.Hex("#404040"), s.Hex("#505050")
		t.AccentHover, t.AccentPressed = s.Hex("#E2E2E2"), s.Hex("#CCCCCC")
	} else {
		t.Background, t.Text, t.TextMuted = s.Hex("#F8F8F8"), s.Hex("#1C1C1C"), s.Hex("#545454")
		t.Surface, t.SurfaceHover, t.SurfacePressed = s.Hex("#FFFFFF"), s.Hex("#EEEEEE"), s.Hex("#DEDEDE")
		t.AccentHover, t.AccentPressed = s.Hex("#343434"), s.Hex("#494949")
	}
	t.Accent, t.AccentText = t.Text, t.Background
	t.InactiveAccent, t.Focus, t.Selection = t.Accent, t.Accent.Alpha(.55), t.Accent.Alpha(.20)
	t.Border, t.Radius, t.FontSize = t.Text.Alpha(.12), 8, 14
	t.Font = "MiSans, Microsoft YaHei, sans-serif"
	return t
}
