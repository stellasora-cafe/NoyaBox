// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

// Each version covers that product's terms and privacy policy together.
// Changing one product's documents must never opt the user into the other.
type agreement struct {
	product, filename, version string
}

var (
	toolboxAgreement = agreement{"noyabox", "noyabox-consent.txt", d.AgreementVersion}
	campAgreement    = agreement{"trekker-camp", "camp-consent.txt", "1.0"}
)

func (a agreement) link(document string) string {
	return "https://www.stellasora.cafe/" + a.product + "/" + document + "/"
}
func (a agreement) savedVersion(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, a.filename))
	if err != nil {
		return ""
	}
	return string(data)
}
func (a agreement) accepted(dir string) bool {
	return a.savedVersion(dir) == a.version
}
func (a agreement) accept(dir string) error {
	return os.WriteFile(filepath.Join(dir, a.filename), []byte(a.version), 0600)
}
func (a agreement) withdraw(dir string) error {
	err := os.Remove(filepath.Join(dir, a.filename))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// HasToolboxConsent also gates the non-interactive Steam startup path.
func HasToolboxConsent(dir string) bool { return toolboxAgreement.accepted(dir) }

// HasCampConsent gates background synchronization independently of the launcher.
func HasCampConsent(dir string) bool { return campAgreement.accepted(dir) }

func (p *panel) startupBackdrop() {
	t := p.skin()
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(t.Background)).
		Draw(func(c *ui.Painter, r ui.Rect) { drawSky(c, r, t) })
}

func (p *panel) launcherConsent(accepted bool, start, quit, launcher func()) {
	if accepted {
		launcher()
		return
	}
	ready := ui.NewSignal(false)
	ui.Show(ready, launcher, func() {
		p.startupBackdrop()
		p.agreementDialog(toolboxAgreement, func() {
			start()
			ready.Set(true)
		}, quit)
	})
}

func (p *panel) agreementDialog(a agreement, proceed, decline func()) {
	t, ctx := p.skin(), ui.Current()
	const localDiagnostics = "故障摘要在本机保留 7 天，可预览和导出。联网检查诊断服务时会显示来源 IP。"
	const optionalReports = "诊断遥测默认关闭，需另行同意。授权维护者可查看报告，并按需借助 AI 排障。报告最多可读 30 天，匿名硬件统计长期保留。"
	title, yes, no := "欢迎使用尘沙工具箱", "同意并继续", "不同意并退出"
	lines := []string{
		"打开后，工具箱会查找电脑上的《星塔旅人》，联网更新游戏资讯。工具箱新版会在后台下载并校验，等你点击「重启更新」后安装。",
		"抓取记录时，工具箱会从游戏进程读取 UID、招募记录和好感度，保存在这台电脑上。你可以稍后再连接旅人营地。",
		localDiagnostics + optionalReports,
		"关闭窗口会收起到托盘，右键托盘图标即可退出。",
	}
	var dismiss func()
	if a == campAgreement {
		title, yes, no = "连接旅人营地", "同意并继续", "暂不连接"
		lines = []string{
			"首次连接时，在浏览器里选好营地账号并授权。以后这台电脑会记住你的选择。",
			"每个游戏账号都由你确认绑定。绑定后，两端会自动同步 UID、游戏资料、招募记录和旅人好感度。",
			"新资料只有你能看到。解绑后历史仍会保留，随时可以在营地删除。",
		}
		dismiss = decline
	} else if a == toolboxAgreement {
		// A previous agreement establishes prior use, never consent to the
		// updated terms or the separate diagnostic offer.
		switch a.savedVersion(p.dataDirectory) {
		case "1.0", "1.1", "1.2", "1.3", "1.4", "1.5":
			title = "工具箱协议更新"
			lines = []string{localDiagnostics, optionalReports}
		}
	}
	problem := ui.NewSignal("")
	p.animatedModal(dismiss, t, func() {
		ui.Column().Style(s.Width(func() float32 { return min(480, ctx.Size().Get().Width-92) }), s.Gap(16)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				if a == toolboxAgreement {
					ui.Box().Style(s.Width(46), s.Height(46)).Draw(drawBadge)
				} else {
					symbol(iconCamp, 30, t.Text)
				}
				ui.Text(title).Style(s.FontSize(21), s.FontWeight(s.Bold))
				ui.Spacer()
				iconButton(iconClose, no).Key("agreement-close").OnClick(decline)
			})
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(func() float32 { return ctx.Size().Get().Height - 256 })).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(11), s.Padding(0, 8, 0, 0)).Children(func() {
					for _, line := range lines {
						ui.Text(line).Style(s.Width(s.Fill), s.FontSize(15))
					}
					ui.Show(func() bool { return problem.Get() != "" }, func() {
						ui.Text(problem).Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(paletteOf(t).coral)).Selectable()
					})
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("请阅读并确认").Style(s.FontSize(13), s.TextColor(t.TextMuted))
				for _, doc := range [][2]string{{"terms", "服务条款"}, {"privacy", "隐私政策"}} {
					url := a.link(doc[0])
					actionButton(doc[1]).Key(a.product + "-" + doc[0]).Tooltip(url).OnClick(func() {
						if mygo.Shell.OpenExternal(url) != nil {
							problem.Set("请复制网址到浏览器打开 " + url)
						}
					}).Children(func() { symbol(iconExternal, 13, t.TextMuted) })
				}
				ui.Spacer()
				ui.Text("v"+a.version).Style(s.FontSize(13), s.TextColor(t.TextMuted))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.Spacer()
				actionButton(no).Key("agreement-decline").OnClick(decline)
				primaryButton(yes).Key("agreement-accept").OnClick(func() {
					if a.accept(p.dataDirectory) != nil {
						problem.Set("无法保存选择，请检查工具箱数据目录的写入权限后重试。")
						return
					}
					proceed()
				})
			})
		})
	})
}

func (p *panel) agreementLinks(a agreement) {
	p.aboutLink(a.product+"-review-terms", "服务条款", a.link("terms"))
	p.aboutLink(a.product+"-review-privacy", "隐私政策", a.link("privacy"))
}
