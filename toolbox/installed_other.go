// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

//go:build !windows

package toolbox

import "errors"

func installedToolbox() bool              { return false }
func syncInstalledVersion(string)         {}
func moveUpdateFile(string, string) error { return errors.New("仅支持 Windows") }
