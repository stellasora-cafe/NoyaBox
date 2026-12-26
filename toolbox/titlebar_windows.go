// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func windowMoving(hwnd uintptr) bool {
	var info windows.GUIThreadInfo
	info.Size = uint32(unsafe.Sizeof(info))
	if hwnd == 0 || windows.GetGUIThreadInfo(windows.GetCurrentThreadId(), &info) != nil {
		return false
	}
	// A caption press can already have capture while Windows is waiting
	// for the pointer to cross the drag threshold.
	return uintptr(info.MoveSize) == hwnd || uintptr(info.Capture) == hwnd
}
