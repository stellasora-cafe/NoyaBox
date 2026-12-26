//go:build !windows

// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"os"
	"time"
)

func DetachConsole() {}

func LaunchedBySteam() bool {
	return os.Getenv("SteamOverlayGameId") != "" || os.Getenv("SteamGameId") != "" || os.Getenv("SteamAppId") != ""
}

func WaitForPIDExit(int, time.Duration) bool { return true }

func (profile regionProfile) gameRunning(string) bool            { return false }
func (profile regionProfile) matchGameProcess(string, bool) bool { return false }
func (profile regionProfile) detectInstallations() []string      { return nil }
func (profile regionProfile) clearGameSettings() error           { return nil }

func (profile regionProfile) launchGame(context.Context, string, []string) error {
	return errors.New(profile.label + "启动器需要 Windows")
}

func (profile regionProfile) launchGameAndWait(context.Context, string, []string) (bool, error) {
	return false, errors.New(profile.label + "启动器需要 Windows")
}

func (profile regionProfile) desktopShortcut(string) (string, error) {
	return "", errors.New("桌面快捷方式需要 Windows")
}
