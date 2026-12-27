//go:build mygo_automation && (devbuild || profile_test)

// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package main

// The desktop plugin auto-discovers instances even without MYGO_AUTOMATION.
// Only tools/mygo-ui.ps1 should include it in an isolated UI test.
import _ "github.com/egoist/mygo/plugins/automation"
