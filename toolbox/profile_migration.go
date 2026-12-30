// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

// ProfileMigration delays all launcher writes until the player picks a profile.
type ProfileMigration struct {
	Source     string
	OnComplete func()
	busy       *ui.Signal[bool]
}

func (p *panel) launcherMigration(m *ProfileMigration, quit, next func()) {
	if m == nil {
		next()
		return
	}
	ready := ui.NewSignal(false)
	ui.Show(ready, next, func() {
		p.startupBackdrop()
		p.migrationDialog(m, quit, func() {
			if m.OnComplete != nil {
				m.OnComplete()
			}
			ready.Set(true)
		})
	})
}

func (p *panel) migrationDialog(m *ProfileMigration, quit, proceed func()) {
	t, view := p.skin(), ui.Current()
	ctx, cancel := context.WithCancel(p.parent)
	ui.OnCleanup(cancel)
	busy := ui.NewSignal(false)
	m.busy = busy
	problem := ui.NewSignal("")
	var bundle d.Bundle
	leftovers := ui.NewSignal(false)
	choose := func(copyOld bool) {
		if busy.Peek() || leftovers.Peek() {
			return
		}
		busy.Set(true)
		problem.Set("")
		dir := p.dataDirectory
		bundle = nil
		go func() {
			work, trace := evidence.Begin(ctx, evidence.Patch{}, nil)
			evidence.Phase(work, "app", "migration")
			var err error
			if copyOld {
				err = noyabox.MigrateDataDir(ctx, m.Source, dir)
			} else if ctx.Err() == nil {
				// An existing new directory also remembers the choice on restart.
				err = os.Mkdir(dir, 0700)
			}
			var local d.Bundle
			if err != nil {
				snap := localFailure(trace, evidence.Capture(err), "请检查档案目录、磁盘空间和文件权限。")
				local, _ = snap.Manual("", false)
			} else {
				trace.Finish("ok", nil)
			}
			committed := err == nil || errors.Is(err, noyabox.ErrLegacyCleanup)
			var appearance launcherAppearance
			if committed {
				appearance = readAppearance(dir)
			}
			view.Post(func() {
				if ctx.Err() != nil {
					return
				}
				busy.Set(false)
				bundle = local
				if !committed {
					switch {
					case errors.Is(err, os.ErrExist):
						problem.Set("发现已有的尘沙工具箱档案，请重新打开工具箱。")
					case errors.Is(err, os.ErrNotExist):
						problem.Set("找不到旧档案，请检查原目录或使用全新档案。")
					default:
						problem.Set("未能创建档案，请检查磁盘空间和文件权限后重试。\n" + evidence.Clean(err.Error()))
					}
					return
				}
				p.appearance = appearance
				if err != nil {
					leftovers.Set(true)
					return
				}
				proceed()
			})
		}()
	}
	p.animatedModal(nil, t, func() {
		ui.Column().Key("migration").Style(s.Width(480), s.Gap(16)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Box().Style(s.Width(46), s.Height(46)).Draw(drawBadge)
				ui.Text(func() string {
					if leftovers.Get() {
						return "档案已迁移"
					}
					return "是否从星塔工具箱迁移？"
				}).Style(s.FontSize(21), s.FontWeight(s.Bold))
				ui.Spacer()
				iconButton(iconClose, "退出工具箱").Key("migration-close").Disabled(busy).OnClick(quit)
			})
			ui.Show(leftovers, func() {
				ui.Text("新档案已可使用。部分旧文件未能删除，可以稍后到以下目录查看。").Style(s.Width(s.Fill), s.FontSize(15))
				ui.Text(m.Source).Style(s.Width(s.Fill), s.FontSize(14), s.TextColor(t.TextMuted)).Selectable()
			}, func() {
				ui.Text("迁移会带上游戏路径、工具箱设置、招募记录和旅人好感度。新档案校验通过后，会自动删除星塔工具箱的旧档案目录。").Style(s.Width(s.Fill), s.FontSize(15))
				ui.Text("选择全新档案会保留旧文件，以后不再询问。").Style(s.Width(s.Fill), s.FontSize(14), s.TextColor(t.TextMuted))
			})
			ui.Show(func() bool { return problem.Get() != "" }, func() {
				actionButton("导出诊断包").Key("migration-export").Disabled(busy).OnClick(func() {
					if _, err := p.saveLocalBundle(bundle); err != nil {
						problem.Set("诊断包保存失败，请检查写入权限。")
					}
				})
				ui.Text(problem).Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(paletteOf(t).coral))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Show(busy, func() {
					ui.Spinner()
					ui.Text("正在准备档案…").Style(s.FontSize(13), s.TextColor(t.TextMuted))
				})
				ui.Spacer()
				ui.Show(leftovers, func() {
					primaryButton("继续").Key("migration-continue").OnClick(proceed)
				}, func() {
					actionButton("使用全新档案").Key("migration-fresh").Disabled(busy).OnClick(func() { choose(false) })
					primaryButton("迁移档案").Key("migration-copy").Disabled(busy).OnClick(func() { choose(true) })
				})
			})
		})
	})
}
