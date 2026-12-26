//go:build !windows

// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

func windowMoving(uintptr) bool { return false }
