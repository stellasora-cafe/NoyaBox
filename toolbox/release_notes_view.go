// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

type updateOffer struct {
	tag    string
	prompt bool
}

func (p *panel) updateOffer() updateOffer {
	tag := p.pendingUpdate.Tag
	return updateOffer{tag, tag != "" && tag != p.appearance.SeenUpdate &&
		!p.toolboxChecking && !p.installingUpdate && !p.updateBlocked() && p.alertTitle == "" &&
		!p.tools && !p.regionsOpen && !p.diagnostics}
}

// Keep the one-click restart after dismissal. If the prompt was deferred
// while using another page, show the notes before the first restart.
func (p *panel) reviewOrInstallUpdate() {
	if p.pendingUpdate.Tag != p.appearance.SeenUpdate && !p.updateBlocked() && !p.toolboxChecking {
		p.signals.updateNotes.Set(p.pendingUpdate.Tag)
		return
	}
	p.installSelfUpdate()
}

func (p *panel) updateNotesView() {
	v, ctx := p.signals, ui.Current()
	ui.Watch(func() updateOffer {
		next := v.updateReady.Get()
		next.prompt = next.prompt && ctx.WindowActive().Get() &&
			(!v.settings.Get() || v.settingsTab.Get() == 0 || v.settingsTab.Get() == aboutTab)
		return next
	}, func(next, prev updateOffer) {
		// A background recheck can replace or withdraw the verified offer.
		if next.tag != prev.tag {
			v.updateNotes.Set("")
		}
		if next.prompt && !ctx.FocusInOverlay() && !ctx.PopoverMenuOpen() &&
			(p.window == nil || p.window.IsVisible() && !p.window.IsMinimized()) {
			v.updateNotes.Set(next.tag)
		}
	})
	ui.Dynamic(func() {
		if tag := v.updateNotes.Get(); tag != "" {
			p.updateNotesDialog(tag)
		}
	})
}

func (p *panel) updateNotesDialog(tag string) {
	v, ctx, t := p.signals, ui.Current(), p.skin()
	client := httpClient
	// This task belongs to this dialog only. Closing it cancels the request
	// and discards late results, including when the signed target changes.
	notes := ui.NewAsync(nil, func(ctx context.Context, _ struct{}) (string, error) {
		return fetchReleaseNotes(ctx, client, tag), nil
	})
	dismiss := func() {
		v.updateNotes.Set("")
		if tag == p.pendingUpdate.Tag && tag != p.appearance.SeenUpdate {
			p.appearance.SeenUpdate = tag
			p.saveAppearance()
		}
	}
	p.animatedModal(dismiss, t, func() {
		ui.Column().Style(s.Width(func() float32 { return min(520, ctx.Size().Get().Width-92) }), s.Gap(14)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Box().Style(s.Width(42), s.Height(42)).Draw(drawBadge)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
					ui.Text(noyabox.NameZH+" "+tag+" 已就绪").Style(s.FontSize(19), s.FontWeight(s.Bold))
					ui.Text("当前版本 "+aboutVersion()+" · 新版已下载并通过校验").Style(s.FontSize(13), s.TextColor(t.TextMuted))
				})
				iconButton(iconClose, "关闭更新日志").Key("close-update-notes").OnClick(dismiss)
			})
			ui.Text("更新日志").Style(s.FontSize(16), s.FontWeight(s.Medium))
			ui.ScrollView().Key("update-notes").Style(s.Width(s.Fill), s.MinHeight(54), s.MaxHeight(func() float32 {
				return min(340, ctx.Size().Get().Height-264)
			}), s.Padding(0, 12, 0, 0)).Children(func() {
				ui.Loading(func() {
					ui.Text("正在读取更新日志…").Style(s.FontSize(14), s.TextColor(t.TextMuted))
				}, func() {
					ui.Text(func() string {
						if body := notes.Get(); body != "" {
							return body
						}
						return "暂时无法获取更新日志，仍可重启更新。"
					}).Style(s.Width(s.Fill), s.FontSize(15), s.LineHeight(1.8)).Selectable()
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				p.aboutLink("update-history", "历史版本", "https://github.com/"+releaseRepo+"/releases")
				ui.Spacer()
				actionButton("稍后再说").Key("defer-update").OnClick(dismiss)
				primaryButton("重启更新").Key("confirm-update").Disabled(func() bool { return v.options.Get().toolboxChecking }).OnClick(func() {
					if tag == p.pendingUpdate.Tag {
						dismiss()
						p.installSelfUpdate()
					}
				})
			})
		})
	})
}
