// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
	_ "golang.org/x/image/webp"
)

var (
	iconInfo     = glyph(`<circle cx="12" cy="12" r="9"/><path d="M12 11v5m0-9v.2" stroke-width="2.3"/>`)
	iconExternal = glyph(`<path d="M6 18 18 6M7 6h11v11"/>`)
)

// The same avatar used on the StellaSora Cafe documentation home page.
//
//go:embed cafe-avatar.webp
var cafeAvatarData []byte

var cafeAvatar = sync.OnceValue(func() *ui.Bitmap {
	img, _ := ui.DecodeBitmap(cafeAvatarData)
	return img
})

func aboutVersion() string {
	version := currentToolboxVersion()
	if !stableTag.MatchString(version) {
		if noyabox.DevBuild {
			return "开发版"
		}
		return "本地构建"
	}
	if noyabox.DevBuild {
		return version + " · 开发版"
	}
	return version
}

func (p *panel) aboutLink(key, label, url string) {
	actionButton(label).Key(key).Tooltip(url).OnClick(func() {
		if err := mygo.Shell.OpenExternal(url); err != nil {
			p.alertTitle, p.alertMessage = "无法打开"+label, "请在浏览器中访问 "+url
			p.publish()
		}
	}).Children(func() { symbol(iconExternal, 14, s.Palette.TextMuted) })
}

func (p *panel) aboutPage() {
	t := p.skin()
	notices := ui.NewSignal(false)
	withdraw := ui.NewSignal(false)
	ui.ScrollView().Key("about").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(14), s.Padding(1, 6, 18, 1)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(18), s.Padding(8, 16, 16, 10)).Children(func() {
				ui.Box().Style(s.Width(84), s.Height(84), s.NoShrink(true)).Draw(drawBadge)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
						ui.Text(noyabox.NameZH).Style(s.FontSize(24), s.FontWeight(s.Bold))
						ui.Text(noyabox.NameEN).Style(s.FontSize(17), s.TextColor(t.TextMuted))
					})
					ui.Text(aboutVersion()+"  ·  MIT 许可证").Style(s.FontSize(14), s.TextColor(t.TextMuted)).Selectable()
				})
				p.aboutLink("about-source", "项目源码", "https://github.com/"+releaseRepo)
			})
			ui.Dynamic(func() {
				opt := p.signals.options.Get()
				tag := p.signals.updateReady.Get().tag
				detail := opt.toolbox
				if detail == "" {
					detail = "正式版会在后台下载并校验更新，准备好后可一键重启。"
				}
				settingLine("工具箱更新", detail, func() {
					if tag != "" {
						actionButton("更新日志").Key("about-update-notes").OnClick(func() { p.signals.updateNotes.Set(tag) })
					}
					if opt.url != "" {
						p.aboutLink("about-release", "查看新版", opt.url)
					}
					actionButton("检查更新").Key("about-check-update").Disabled(opt.toolboxChecking).OnClick(func() { p.checkSelfUpdate(true) })
				})
			})
			card().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(18)).Children(func() {
					if avatar := cafeAvatar(); avatar != nil {
						tile := ui.Box().Style(s.Width(90), s.Height(90), s.NoShrink(true))
						smoothCover(tile, 16, avatar, t.Surface, ui.LinearGradient{}, s.Transparent, 0)
					}
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(8)).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
							ui.Text("星塔咖啡厅").Style(s.FontSize(18), s.FontWeight(s.Bold))
							ui.Text("StellaSora Cafe").Style(s.FontSize(14), s.TextColor(t.TextMuted))
						})
						ui.Text("尘沙工具箱是玩家制作的非官方项目。"+feedbackRoute).Style(s.Width(s.Fill), s.FontSize(14))
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
							p.aboutLink("about-feedback", "反馈问题", "https://github.com/"+releaseRepo+"/issues/new")
							p.aboutLink("about-camp", "旅人营地", "https://camp.stellasora.cafe/")
							p.aboutLink("about-docs", "产品文档", "https://docs.stellasora.cafe/noyabox/")
							p.aboutLink("about-contact", "投诉与监管联系", "https://www.stellasora.cafe/contact/")
						})
					})
				})
			})
			pal := paletteOf(t)
			button := ui.ButtonBase().Key("third-party-notices").Label("第三方许可").
				Style(s.Width(s.Fill), s.Padding(16, 20), s.Radius(cardRadius), s.Gap(14), s.Align(s.Center)).
				OnClick(func() { notices.Set(true) })
			smoothControl(button, func() (s.Color, s.Color) { return pal.card, pal.line }, t.SurfaceHover, t.SurfacePressed).Children(func() {
				symbol(iconRecords, 21, t.Text)
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
					ui.Text("第三方许可").Style(s.FontSize(15), s.FontWeight(s.Medium))
					ui.Text("查看开源组件的许可证与游戏素材的归属声明").Style(s.FontSize(13), s.TextColor(t.TextMuted))
				})
				symbol(iconNext, 18, t.TextMuted)
			})
			settingCard(t, iconRecords, "尘沙工具箱协议", func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					p.agreementLinks(toolboxAgreement)
					ui.Spacer()
					actionButton("撤回同意").Key("withdraw-consent").OnClick(func() { withdraw.Set(true) })
				})
			})
		})
	})
	ui.Show(withdraw, func() {
		p.messageModal("撤回工具箱协议同意", "撤回后退出工具箱并清空待发报告，下次启动需重新同意。已发报告可在「本地诊断」中删除。档案和营地授权保留，如需断开，请先在旅人营地设置中操作。", "撤回并退出", func(ok bool) {
			withdraw.Set(false)
			if ok {
				if p.reports != nil && p.reports.Set(false) != nil {
					p.alertTitle, p.alertMessage = "诊断授权撤回未能保存", "已暂停本次发送。请确认数据目录可写后重试撤回。不能确认下次启动时的状态。"
					p.publish()
					return
				}
				if err := toolboxAgreement.withdraw(p.dataDirectory); err != nil {
					p.alertTitle, p.alertMessage = "撤回失败", "请检查工具箱数据目录的写入权限后重试。"
					return
				}
				mygo.App.Quit()
			}
		})
	})
	ui.Show(notices, func() {
		ctx := ui.Current()
		closeNotices := func() { notices.Set(false) }
		p.animatedModal(closeNotices, t, func() {
			ui.Column().Style(s.Width(func() float32 { return min(740, ctx.Size().Get().Width-100) }), s.Gap(14)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					ui.Text("第三方许可").Style(s.FontSize(19), s.FontWeight(s.Bold))
					ui.Spacer()
					iconButton(iconClose, "关闭第三方许可").Key("close-notices").OnClick(closeNotices)
				})
				ui.ScrollView().Key("notice-text").Style(s.Width(s.Fill), s.Height(func() float32 { return min(520, ctx.Size().Get().Height-200) }), s.Padding(0, 14, 0, 0)).Children(func() {
					ui.Text(noyabox.ThirdPartyNotices).Style(s.Width(s.Fill), s.FontSize(14)).Selectable()
				})
			})
		})
	})
}
