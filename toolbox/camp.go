// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	_ "embed"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
	"github.com/stellasora-cafe/noyabox/camp"
	"github.com/stellasora-cafe/noyabox/tracker"
)

const campTab = 3

// Original square mark from trekker-camp's branding/icon-v1.svg.
//
//go:embed trekker-camp.svg
var campIconSVG []byte

var iconCamp = ui.MustParseSVG(campIconSVG)

type campLink struct {
	campService *camp.Service
	campState   camp.State
	campPrompt  camp.Command
}
type campSignals struct {
	campState  *ui.Signal[camp.State]
	campPrompt *ui.Signal[camp.Command]
}

func (p *panel) showWindow() {
	if p.window.IsMinimized() {
		p.window.Restore()
	}
	p.window.Show()
	p.window.Focus()
}

func (p *panel) installTray() *mygo.Tray {
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "noyabox", Icon: logoPNG, ToolTip: noyabox.NameZH,
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: "打开" + noyabox.NameZH, Click: func(*mygo.MenuItem, *mygo.Window) { p.showWindow() }},
			{Label: "旅人营地", Click: func(*mygo.MenuItem, *mygo.Window) {
				p.showWindow()
				if p.signals != nil {
					p.diagnostics = false
					p.settingsOpen = true
					p.signals.settingsTab.Set(campTab)
					p.publish()
				}
			}},
			mygo.Separator(),
			{Label: "退出工具箱", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		})})
	if err != nil {
		p.reports.Note("tray", "failed", err.Error())
		p.record("创建系统托盘", err.Error())
		return nil
	}
	tray.OnClick(p.showWindow)
	return tray
}

func campRegion(dir string, proc tracker.Process) string {
	if !filepath.IsAbs(proc.Path) {
		return ""
	}
	found := ""
	for _, region := range launcherRegions {
		profile := region.profile()
		if !strings.EqualFold(profile.executable, proc.Name) {
			continue
		}
		path := savedInstallDirectory(dir, profile)
		if path == "" || !strings.EqualFold(filepath.Clean(proc.Path), filepath.Join(path, profile.executable)) {
			continue
		}
		if found != "" {
			return ""
		}
		found = string(region)
	}
	return found
}

func (p *panel) startCamp(connect bool) {
	dir, ctx := p.dataDirectory, p.parent
	p.campService = camp.Start(ctx, camp.Options{Directory: dir, Browser: mygo.Shell.OpenExternal, ConnectOnStart: connect,
		Region: func(proc tracker.Process) string { return campRegion(dir, proc) },
		Changed: func(st camp.State) {
			p.render(ctx, func() {
				if reflect.DeepEqual(st, p.campState) {
					return
				}
				old := p.campState
				p.campState = st
				if st.MismatchUID != "" && st.MismatchUID != old.MismatchUID {
					p.accountFailure(st.MismatchRegion)
				}
				if old.OwnerID != st.OwnerID || (p.campPrompt.Action == "bind" && !slices.Contains(st.Discoveries, p.campPrompt.Candidate)) {
					p.campPrompt = camp.Command{}
				}
				if a := p.tracker; a != nil && a.campLabel != "" {
					idx := slices.IndexFunc(st.Cards, func(c camp.Card) bool { return c.Mirror == a.output })
					if idx < 0 {
						p.closeTools()
					} else if !slices.Contains(old.Cards, st.Cards[idx]) {
						a.refreshChanged()
					}
				}
				if !st.Busy && p.campPrompt.Action == "" {
					for _, d := range st.Discoveries {
						if d.Skipped || slices.Contains(old.Discoveries, d) && !old.Busy {
							continue
						}
						p.campPrompt = camp.Command{Action: "bind", OwnerID: st.OwnerID, Candidate: d}
						if !p.window.IsVisible() || p.window.IsMinimized() {
							n := mygo.NewNotification(mygo.NotificationOptions{Title: noyabox.NameZH, Body: "发现新的游戏账号，请返回工具箱确认是否绑定旅人营地。", Silent: true})
							n.OnClick(p.showWindow)
							_ = n.Show()
						}
						break
					}
				}
			})
		}})
}
func (p *panel) sendCamp(cmd camp.Command) {
	if p.campService != nil {
		p.campService.Do(cmd)
	}
}
func (p *panel) campAction(action string) {
	if action == "login" && p.campService == nil {
		p.promptCamp(camp.Command{Action: "consent"})
		return
	}
	p.sendCamp(camp.Command{Action: action, OwnerID: p.campState.OwnerID})
}
func (p *panel) promptCamp(cmd camp.Command) {
	cmd.OwnerID = p.campState.OwnerID
	p.campPrompt = cmd
	p.publish()
}
func (p *panel) campDialog() {
	v := p.signals
	ui.Dynamic(func() {
		cmd := v.campPrompt.Get()
		if cmd.Action == "" || v.confirm.Get() || v.alert.Get()[0] != "" || v.decision.Get() != nil || v.dialog != nil && v.dialog.Get().action != "" {
			return
		}
		var title, body, button string
		target := launcherRegion(cmd.Target.Region).profile().label + " · UID " + cmd.Target.UID
		switch cmd.Action {
		case "consent":
			closePrompt := func() {
				p.campPrompt = camp.Command{}
				p.publish()
			}
			p.agreementDialog(campAgreement, func() {
				closePrompt()
				p.startCamp(true)
			}, closePrompt)
			return
		case "bind":
			d := cmd.Candidate
			title, button = "绑定到旅人营地", "确认绑定"
			body = fmt.Sprintf("%s · %s   Lv.%d\nUID %s\n\n绑定到 @%s 后，个人资料、抽卡记录和旅人好感度将自动双向同步。资料默认仅自己可见，可在营地逐项公开。", launcherRegion(d.Region).profile().label, d.Nickname, d.Level, d.UID, p.campState.Username)
		case "unbind":
			title, button = "解除绑定", "解除绑定"
			body = target + "\n\n停止同步并隐藏资料卡。营地永久保留历史，重新绑定可恢复。可在营地单独删除记录。"
		case "legacy":
			title, button = "确认旧档案所属区服", "合并抽卡记录"
			body = target + "\n\n旧档只有 UID，无法识别区服。请确认旧档案中的抽卡记录全部属于这个账号。合并会上传到 @" + p.campState.Username + "，并保留本机原文件。"
		default:
			return
		}
		p.messageModal(title, body, button, func(ok bool) {
			p.campPrompt = camp.Command{}
			if ok {
				p.sendCamp(cmd)
			} else if cmd.Action == "bind" {
				cmd.Action = "skip"
				p.sendCamp(cmd)
			}
			p.publish()
		})
	})
}

func campDate(ms int64) string {
	if ms == 0 {
		return "等待读取"
	}
	return time.UnixMilli(ms).Local().Format("01-02 15:04")
}
func (p *panel) campPage() {
	t, v := p.skin(), p.signals
	active := func() bool { return v.campState.Get().OwnerID != "" }
	busy := func() bool { return v.campState.Get().Busy }
	p.settingsBody(func() {
		settingCard(t, iconCamp, "营地账号", func() {
			ui.Show(active, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
					ui.Text(func() string { return "@" + v.campState.Get().Username }).Style(s.FontSize(19), s.FontWeight(s.Bold))
					pill("已连接", paletteOf(t).up)
					ui.Spacer()
					actionButton("个人主页").Key("camp-profile").OnClick(func() { _ = mygo.Shell.OpenExternal(camp.Origin + "/@" + url.PathEscape(p.campState.Username)) })
					actionButton("断开连接").Key("camp-logout").Disabled(busy).OnClick(func() { p.campAction("logout") })
				})
				ui.Text(func() string { return v.campState.Get().Status }).Style(s.Width(s.Fill), s.TextColor(t.TextMuted), s.FontSize(13))
			}, func() {
				ui.Show(func() bool { return v.campState.Get().Authorizing }, func() {
					settingLine("等待浏览器授权", "请在营地确认账号和权限，三分钟后自动取消。", func() { actionButton("取消授权").Key("camp-cancel").OnClick(func() { p.campAction("cancel") }) })
				}, func() {
					settingLine("同步你的游戏档案", "连接后可在其他电脑恢复抽卡记录、旅人好感度和游戏资料。", func() {
						primaryButton("连接旅人营地").Key("camp-login").Disabled(busy).OnClick(func() { p.campAction("login") })
					})
				})
			})
			ui.Show(func() bool { return v.campState.Get().Problem != "" }, func() {
				ui.Text(func() string { return v.campState.Get().Problem }).Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(paletteOf(t).coral))
			})
		})
		ui.Show(active, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				symbol(iconRecords, 16, t.Text)
				sectionTitle("游戏档案")
				ui.Spacer()
				ui.Show(busy, func() { ui.Spinner() })
				actionButton("立即同步").Key("camp-sync").Disabled(busy).OnClick(func() { p.campAction("sync") })
			})
			ui.Show(func() bool { st := v.campState.Get(); return len(st.Cards)+len(st.Discoveries) == 0 }, func() {
				trackerCardBody(func() {
					ui.Text("暂无绑定。登录游戏后，工具箱会自动识别区服和账号。").Style(s.Width(s.Fill), s.TextColor(t.TextMuted))
				})
			})
			ui.For(func() []camp.Candidate { return v.campState.Get().Discoveries }, func(d camp.Candidate) string { return d.Key() }, func(d camp.Candidate) {
				ui.Dynamic(func() {
					for _, row := range v.campState.Get().Discoveries {
						if row.Key() != d.Key() {
							continue
						}
						trackerCardBody(func() {
							settingLine(row.Nickname+" · "+launcherRegion(row.Region).profile().label, fmt.Sprintf("UID %s   ·   Lv.%d   ·   未绑定", row.UID, row.Level), func() {
								primaryButton("绑定").Disabled(busy).OnClick(func() { p.promptCamp(camp.Command{Action: "bind", Candidate: row}) })
							})
						})
						break
					}
				})
			})
			// Keep the guide mounted across sync snapshots, including the
			// one that finishes loading history and starts its exit.
			ui.ForStore(func() []camp.Card { return v.campState.Get().Cards }, func(c camp.Card) string { return c.ID }, p.campCard)
		})
		settingCard(t, iconHeart, "同步与隐私", func() {
			settingLine("旅人营地协议", "了解社区服务和游戏档案的处理方式。", func() { p.agreementLinks(campAgreement) })
			p.foldSection("camp-history-help", func() bool {
				return !slices.ContainsFunc(v.campState.Get().Cards, func(c camp.Card) bool { return c.WaitingHistory })
			}, func() {
				open := ui.NewSignal(false)
				settingLine("同步抽卡记录", "在游戏中打开招募记录，逐个加载卡池。", func() {
					ui.Show(open, func() {
						actionButton("收起指引").Key("camp-hide-guide").Style(p.slideIn(pageMotion, 0, 0)).OnClick(func() { open.Set(false) })
					}, func() {
						actionButton("查看指引").Key("camp-show-guide").Style(p.slideIn(pageMotion, 0, 0)).OnClick(func() { open.Set(true) })
					})
				})
				p.foldSection("camp-history-guide", open.Get, func() {
					historyGuide(true, "camp-close-guide", func() { open.Set(false) })
				})
			}, s.Gap(10))
			for _, line := range [][2]string{
				{"首次绑定需确认", "国服官服、B服、台服、日服、国际服和韩服独立保存，同服可绑定多个账号。"},
				{"关闭窗口后继续同步", "游戏运行时自动检查变化，游戏退出后常驻托盘。右键托盘图标可彻底退出。"},
				{"新资料默认仅自己可见", "在营地个人主页逐项管理公开权限、选择主卡、预览和分享。断开连接仅停止本机同步。"},
			} {
				settingLine(line[0], line[1], func() {})
			}
		})
	})
}

func campCardInfo(t *ui.Theme, row camp.Card) {
	name := row.Nickname
	if name == "" {
		name = "游戏账号"
	}
	label := launcherRegion(row.Region).profile().label
	status := "等待同步"
	if row.Pending {
		status = "等待补传"
	} else if !row.Synced.IsZero() {
		status = "同步于 " + row.Synced.Local().Format("01-02 15:04")
	}
	trackerRow(func() {
		pill(label, paletteOf(t).well)
		sectionTitle(name)
		if row.Level > 0 {
			ui.Text(fmt.Sprintf("Lv.%d", row.Level))
		}
		ui.Text("UID "+row.UID).Style(s.FontSize(13), s.TextColor(t.TextMuted))
		ui.Spacer()
		ui.Text(status).Style(s.FontSize(12), s.TextColor(t.TextMuted))
	})
	ui.Text(fmt.Sprintf("共 %d 抽   ·   %d 位旅人   ·   资料 %s   ·   好感度 %s", row.Pulls, row.Travelers, campDate(row.ProfileAt), campDate(row.AffinityAt))).Style(s.Width(s.Fill), s.FontSize(13))
}

func (p *panel) campCard(row *ui.Store[camp.Card]) {
	t, v := p.skin(), p.signals
	id := row.Peek().ID
	guideKey := "camp:" + id
	busy := func() bool { return v.campState.Get().Busy }
	card().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Dynamic(func() { campCardInfo(t, row.Get()) })
		p.foldSection(guideKey, func() bool {
			return row.Get().WaitingHistory && !v.hiddenGuides.Get()[guideKey]
		}, func() {
			historyGuide(true, "camp-close-guide-"+id, func() { v.hideGuide(guideKey, true) })
		})
		trackerRow(func() {
			primaryButton("查看档案").Key("camp-archive-" + id).Disabled(func() bool {
				return row.Get().Mirror == "" || v.engine != nil && v.engine.Get().busy
			}).OnClick(func() { p.openCampArchive(row.Peek()) })
			ui.Show(func() bool { return row.Get().WaitingHistory && v.hiddenGuides.Get()[guideKey] }, func() {
				actionButton("查看指引").Key("camp-show-guide-" + id).Style(p.slideIn(pageMotion, 0, -4)).
					OnClick(func() { v.hideGuide(guideKey, false) })
			})
			ui.DynamicOn(func() int { return row.Get().Legacy }, func(legacy int) {
				if legacy > 0 {
					actionButton(fmt.Sprintf("合并本机旧档（%d 抽）", legacy)).Disabled(busy).OnClick(func() { p.promptCamp(camp.Command{Action: "legacy", Target: row.Peek().Summary}) })
				}
			})
			ui.Spacer()
			actionButton("解绑").Key("camp-unbind-" + id).Disabled(busy).OnClick(func() { p.promptCamp(camp.Command{Action: "unbind", Target: row.Peek().Summary}) })
		})
	})
}

func (p *panel) openCampArchive(row camp.Card) {
	if p.tracker != nil && p.tracker.session != nil {
		p.tracker.session.cancel()
	}
	p.stopLocRefresh()
	p.settingsOpen, p.regionsOpen, p.tools, p.locPage = false, false, true, false
	p.tracker = newTracker(p, filepath.Dir(row.Mirror))
	p.tracker.campLabel = launcherRegion(row.Region).profile().label + " · " + row.UID
	p.tracker.tab = 1
	p.tracker.start()
}

func (p *panel) campArchiveView(a *trackerController) {
	v := p.signals
	p.showSection(section{title: "营地档案", items: []sectionItem{
		{key: "camp-records", title: "招募记录", icon: iconRecords, actions: p.trackerGuideAction, body: p.trackerView},
		{key: "camp-affinity", title: "旅人好感度", icon: iconHeart, body: p.trackerView},
	}, current: func() int {
		nav := v.nav.Get()
		if nav.tab == 3 {
			return 1
		}
		return 0
	}, selectItem: func(i int) {
		a.tab = 1 + 2*i
		a.reload()
		p.publish()
	}, footer: func(narrow func() bool) {
		ui.Show(func() bool { return !narrow() }, func() { ui.Text(a.campLabel).Style(s.Width(s.Fill), s.TextColor(s.Palette.TextMuted), s.FontSize(12)) })
	}})
}
