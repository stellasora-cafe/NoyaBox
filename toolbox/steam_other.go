// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

//go:build !windows

package toolbox

import (
	"context"
	"errors"
)

func (regionProfile) steamAction(context.Context, string, string, []string, bool, func(string, int, int)) (string, error) {
	return "", errors.New("Steam 启动仅支持 Windows")
}

func launchSteamApp(string) error {
	return errors.New("Steam 启动仅支持 Windows")
}
