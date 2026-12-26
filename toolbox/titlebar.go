// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Observe the drag handle without capturing it. DragWindow hands the press
// to the OS, which can send a leave and consume the matching button-up.
func titleBarInput(amount *ui.Animated, dragState func() (moving, inside bool)) (func(bool), func(ui.InputEvent)) {
	c := ui.Current()
	var pending func()
	hover := func(in bool) {
		if pending != nil {
			return
		}
		if in {
			amount.Animate(1, ui.Animation{Duration: titleEnterMotion, Ease: easeOutCubic})
		} else {
			amount.Set(0)
		}
	}

	// Only check during a native move. The first check runs after the OS
	// takes the press, including when it starts a nested message loop.
	const interval = 32 * time.Millisecond
	var check func()
	check = func() {
		moving, inside := dragState()
		if moving {
			pending = c.After(interval, check)
			return
		}
		pending = nil
		hover(inside)
	}
	ui.OnCleanup(func() {
		if pending != nil {
			pending()
		}
	})
	press := func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown && ev.Button == 0 && ev.Clicks != 2 && pending == nil {
			hover(true)
			pending = c.After(interval, check)
		}
	}
	return hover, press
}

func (p *panel) titleDragState() (moving, inside bool) {
	w := p.window
	if w == nil || w.IsDestroyed() {
		return false, false
	}
	if windowMoving(w.NativeHandle()) {
		return true, false
	}
	r, pt := w.ContentBounds(), mygo.Screen.CursorScreenPoint()
	return false, w.IsFocused() && pt.X >= r.X && pt.X < r.X+r.Width && pt.Y >= r.Y && pt.Y < r.Y+toolbarHeight
}
