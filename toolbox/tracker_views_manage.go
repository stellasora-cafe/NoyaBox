// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

const trackerNoticesTitle = "第三方许可"

func (s *trackerController) openPath(path string) {
	if err := mygo.Shell.OpenPath(path); err != nil {
		s.status = err.Error()
	}
}

func (s *trackerController) pickRecords(export bool) {
	opts := mygo.OpenDialogOptions{Parent: s.p.window}
	if export {
		opts.Title = "选择导出目录"
		opts.Directory = true
		opts.CreateDirectories = true
	} else {
		opts.Title = "导入招募记录"
		opts.Multiple = true
		opts.Filters = []mygo.FileFilter{{Name: "招募记录", Extensions: []string{"json", "csv"}}}
	}
	paths, err := mygo.Dialog.Open(opts)
	if err != nil {
		s.status = err.Error()
		return
	}
	if len(paths) == 0 || s.p.window.IsDestroyed() {
		return
	}
	client := s.client
	if export {
		runTracker(s, "导出记录", func(ctx context.Context) (tracker.ExportResult, error) { return client.RecordsExport(ctx, paths[0]) }, func(r tracker.ExportResult) string {
			s.folder = paths[0]
			return fmt.Sprintf("已导出 %d 个文件到 %s", len(r.Files), s.folder)
		})
		return
	}
	runTracker(s, "导入记录", func(ctx context.Context) (tracker.ImportResult, error) { return client.RecordsImport(ctx, paths) }, func(r tracker.ImportResult) string {
		return strings.TrimSpace(fmt.Sprintf("已导入 %d 个文件  %s", len(r.Files), strings.Join(r.Failures, " · ")))
	})
}

func (s *trackerController) savedPath(r tracker.PathResult) string {
	s.folder = filepath.Dir(r.Path)
	return "已保存 " + r.Path
}

// pathBox shows a file path the way it is used: whole, selectable, on a
// sunken surface.
func pathBox(label, path string) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))

		ui.Text(path).Style(style.FontSize(13), style.Width(style.Fill), style.Padding(8, 12, 8, 12), style.Radius(10), style.Background(paletteOf(t).sunken)).Selectable()
	})
}

func (s *trackerController) dataView() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	a := s.app.Summary
	card().Style(style.Width(style.Fill)).Children(func() {
		sectionTitle("归档信息")
		ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(4, style.Fr(1))), style.Gap(10)).Children(func() {

			for _, v := range [][2]string{
				{"招募记录", fmt.Sprintf("%d 抽", a.Pulls)},
				{"记录组", fmt.Sprintf("%d 组", a.Groups)},
				{"最早记录", recordDate(a.FirstTime)},
				{"最近记录", recordDate(a.LastTime)},
			} {

				ui.Column().Style(style.Padding(10, 14, 10, 14), style.Gap(3), style.Radius(10), style.Background(paletteOf(t).sunken.Alpha(.75))).Children(func() {
					ui.Text(v[0]).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					ui.Text(v[1]).Style(style.FontSize(17), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true))
				})
			}
		})
	})
	ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(14)).Children(func() {
		card().Style(style.MinWidth(0)).Children(func() {
			sectionTitle("档案文件")
			if s.app.ArchivePath != "" {
				pathBox("当前归档", s.app.ArchivePath)
			}
			trackerRow(func() {
				ui.Button("导入 JSON / CSV").Disabled(s.busy).OnClick(func() { defer s.p.publish(); s.pickRecords(false) })
				ui.Button("导出 JSON / CSV").Disabled(s.busy).OnClick(func() { defer s.p.publish(); s.pickRecords(true) })
			})
		})
		card().Style(style.MinWidth(0)).Children(func() {
			sectionTitle("分享与备份")
			trackerRow(func() {
				ui.Button("生成分享文件").Disabled(s.busy).OnClick(func() {
					defer s.p.publish()
					uid, client := s.app.Summary.UID, s.client
					runTracker(s, "生成分享文件", func(ctx context.Context) (tracker.PathResult, error) { return client.RecordsShare(ctx, uid) }, s.savedPath)
				})
				ui.Button("备份归档").Disabled(s.busy).OnClick(func() {
					defer s.p.publish()
					if s.client != nil {
						runTracker(s, "备份归档", s.client.ArchiveBackup, s.savedPath)
					}
				})
			})
			pathBox("输出目录", s.output)
			trackerRow(func() {
				ui.Button("打开输出目录").OnClick(func() { defer s.p.publish(); s.openPath(s.output) })

				if s.folder != "" && s.folder != s.output {
					ui.Button("打开文件所在目录").OnClick(func() { defer s.p.publish(); s.openPath(s.folder) })
				}
			})
		})
	})
}

func (s *trackerController) accountsView() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	trackerCardBody(func() {
		trackerRow(func() {
			sectionTitle("账号管理")
			ui.Spacer()
			ui.PrimaryButton("创建账号").Key("new-account").Disabled(s.busy).OnClick(func() {
				defer s.p.publish()
				s.modal = "创建账号"
				s.name = ""
				s.newUID = ""
			})
		})

		for _, a := range s.app.Accounts {
			active := a.Key == s.app.ActiveAccount
			row := ui.Row().Key("account-"+a.Key).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12), style.Padding(8, 10, 8, 10), style.Radius(12))
			if active {

				row.Style(style.Background(pal.accentSoft))
			} else {

				row.Style(style.BorderWidth(1), style.BorderColor(pal.line))
			}
			row.Children(func() {
				portraitTile(nil, avatarRound, accountLabel(a), 36, style.Transparent)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Text(accountLabel(a)).Style(style.FontSize(14), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
						if active {
							pill("当前", pal.accent)
						}
					})
					uid := a.UID
					if uid == "" {
						uid = "未设置 UID"
					}
					ui.Text(uid).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
				})
				ui.Button("切换").Disabled(s.busy || active).OnClick(func() { defer s.p.publish(); s.switchAccount(a.Key) })
				ui.Button("重命名").Disabled(s.busy).OnClick(func() {
					defer s.p.publish()
					s.account = a.Key
					s.name = a.Name
					s.modal = "重命名"
				})
				ui.Button("合并").Disabled(s.busy || len(s.app.Accounts) < 2).OnClick(func() {
					defer s.p.publish()
					s.account = a.Key
					s.target = ""
					s.modal = "合并账号"
				})
				ui.Button("删除").Disabled(s.busy || len(s.app.Accounts) < 2).OnClick(func() {
					defer s.p.publish()
					s.account = a.Key
					s.modal = "删除账号"
					s.confirm = true
				})
			})
		}
	})
	ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(14)).Children(func() {
		card().Style(style.MinWidth(0)).Children(func() {
			sectionTitle("账号 UID")

			editUIDValue := ui.NewSignal(s.editUID)
			ui.TextInput(editUIDValue).Placeholder("游戏 UID").Style(style.Width(style.Fill)).OnChange(func() { s.editUID = editUIDValue.Peek() })
			trackerRow(func() {
				ui.Button("保存 UID").Disabled(s.busy).OnClick(func() {
					defer s.p.publish()
					uid, client := strings.TrimSpace(s.editUID), s.client
					runTracker(s, "保存 UID", func(ctx context.Context) (tracker.UIDResult, error) { return client.UIDSave(ctx, uid) }, func(r tracker.UIDResult) string {
						s.editUID = r.UID
						return "已保存 UID " + r.UID
					})
				})
				ui.Button("读取游戏 UID").Disabled(s.busy || s.pid == 0).OnClick(func() {
					defer s.p.publish()
					pid, client := s.pid, s.client
					runTracker(s, "读取 UID", func(ctx context.Context) (tracker.UIDResult, error) { return client.UIDRead(ctx, pid) }, func(r tracker.UIDResult) string {
						s.editUID = r.UID
						return "游戏 UID " + r.UID
					})
				})
			})
		})
		card().Style(style.MinWidth(0)).Children(func() {
			sectionTitle("服务器与偏好")
			trackerRow(func() {
				s.serverSelect()
				ui.Button("同步资源").Disabled(s.busy).OnClick(func() {
					defer s.p.publish()
					client := s.client
					runTracker(s, "同步资源", func(ctx context.Context) (tracker.ResourcesSyncResult, error) {
						return client.ResourcesSync(ctx, false)
					}, trackerSyncMessage)
				})
			})
			ui.Dynamic(func() { s.p.signals.network.Get(); s.bestCFControls() })
		})
		card().Style(style.MinWidth(0), style.ColumnSpan(2)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				sectionTitle("引擎运行信息")
				ui.Spacer()
				if s.source != "" {
					pill(s.source, pal.accent)
				}
				if s.app.Version != "" {
					pill("版本 "+s.app.Version, pal.well)
				}
			})
			ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(10)).Children(func() {
				pathBox("输出目录", s.output)
				pathBox("归档路径", s.app.ArchivePath)
			})
			trackerRow(func() {
				ui.Button("打开输出目录").OnClick(func() { defer s.p.publish(); s.openPath(s.output) })
				ui.Button("重启引擎").Disabled(s.busy).OnClick(s.start)
				ui.Button(trackerNoticesTitle).OnClick(func() { defer s.p.publish(); s.modal = trackerNoticesTitle })
			})
		})
	})
}

func trackerSyncMessage(result tracker.ResourcesSyncResult) string {
	switch {
	case result.Offline:
		return "已使用本地资源"
	case result.Pending || result.Deferred:
		return "资源同步等待中"
	default:
		return fmt.Sprintf("新增条目 %d · 下载头像 %d · 失败 %d", result.Registered, result.Downloaded, result.Failed)
	}
}

func (s *trackerController) bestCFControls() {
	network, host := s.p.cloud, s.bestCFHost
	enabled := network.enabled.Load()

	enabledValue := ui.NewSignal(enabled)
	ui.Checkbox(enabledValue, "Cloudflare 优选 IP").Key("tracker-bestcf").OnChange(func() {
		defer s.p.publish()
		enabled = enabledValue.Peek()
		s.p.signals.network.Update(func(n int) int { return n + 1 })
		if err := network.setEnabled(enabled); err != nil {
			s.status = "保存网络设置失败：" + err.Error()
		}
	})
	if !enabled {
		return
	}

	if host == "" {
		ui.Text("当前资源地址未启用优选 IP").Style(style.FontSize(12))
		return
	}
	status := network.selector.Status(host)
	label := "同步时自动测速"
	if status.ActiveIP != "" {
		label = fmt.Sprintf("%s · %d ms", status.ActiveIP, status.LatencyMS)
	}
	trackerRow(func() {
		ui.Text(label).Style(style.FontSize(12))
		ui.Button("切换节点").Disabled(s.probingBestCF || len(status.Candidates) < 2).OnClick(func() {
			defer s.p.publish()
			network.selector.Rotate(host)
			s.p.signals.network.Update(func(n int) int { return n + 1 })
		})
		title := "重新测速"
		if s.probingBestCF {
			title = "测速中…"
		}
		ui.Button(title).Disabled(s.probingBestCF || s.session == nil).OnClick(func() {
			defer s.p.publish()
			session := s.session
			if session == nil {
				return
			}
			s.probingBestCF = true
			ctx := session.Context
			go func() {
				_, err := network.selector.Select(ctx, host, true)
				s.p.render(ctx, func() {
					if s.session != session {
						return
					}
					s.probingBestCF = false
					if err != nil {
						s.status = "优选 IP 测速失败，将使用可用节点或系统网络"
					}
				})
			}()
		})
	})
}

func (s *trackerController) accountDialogs() {
	c := ui.Current()
	if s.modal == "" {
		return
	}
	if s.modal == trackerNoticesTitle {

		s.p.messageModal(trackerNoticesTitle, tracker.ThirdPartyNotices, "", func(bool) {
			s.modal = ""
		})
		return
	}
	action, key, client := s.modal, s.account, s.client
	if s.confirm {
		message := "将删除账号 " + key + " 的本地档案。"
		if action == "合并账号" {
			message = "将账号 " + key + " 的档案合并至 " + s.target + "。"
		}

		s.p.messageModal(action, message, "确认"+action, func(accepted bool) {
			s.confirm = false
			s.modal = ""
			if !accepted {
				return
			}
			target := s.target
			runTracker(s, action, func(ctx context.Context) (tracker.OKResult, error) {
				if action == "合并账号" {
					return client.AccountsMerge(ctx, key, target)
				}
				return client.AccountsRemove(ctx, key)
			}, nil)
		})
		return
	}
	canContinue := ui.NewSignal(strings.TrimSpace(s.name) != "")
	if action == "合并账号" {
		canContinue = ui.NewSignal(s.target != "")
	}
	s.p.animatedModal(func() { s.modal = "" }, ui.Untrack(c.Theme), func() {
		ui.Column().Style(style.Width(420), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text(action).Style(style.FontSize(20), style.FontWeight(style.Bold))
				ui.Spacer()
				ui.Button("×").Label("关闭账号表单").OnClick(func() { defer s.p.publish(); s.modal = "" })
			})

			if action == "合并账号" {
				var options []string
				selected := "选择目标账号"
				for _, a := range s.app.Accounts {
					if a.Key != key {
						label := accountLabel(a)
						options = append(options, label)
						if a.Key == s.target {
							selected = label
						}
					}
				}

				selectedValue := ui.NewSignal(selected)
				ui.Select(selectedValue, options).OnChange(func() {
					defer s.p.publish()
					selected = selectedValue.Peek()
					for _, a := range s.app.Accounts {
						if accountLabel(a) == selected {
							s.target = a.Key
							canContinue.Set(s.target != "")
							return
						}
					}
				})
			} else {

				nameValue := ui.NewSignal(s.name)
				ui.TextInput(nameValue).Placeholder("账号名称").Key("account-name").Label("账号名称").OnChange(func() {
					s.name = nameValue.Peek()
					canContinue.Set(strings.TrimSpace(s.name) != "")
				})
				if action == "创建账号" {

					newUIDValue := ui.NewSignal(s.newUID)
					ui.TextInput(newUIDValue).Placeholder("UID（可选）").OnChange(func() { s.newUID = newUIDValue.Peek() })
				}
			}
			trackerRow(func() {
				ui.Spacer()
				ui.Button("取消").OnClick(func() { defer s.p.publish(); s.modal = "" })
				ui.PrimaryButton("继续").Disabled(func() bool { return !canContinue.Get() }).OnClick(func() {
					defer s.p.publish()
					if action == "合并账号" {
						s.confirm = true
						return
					}
					name, uid := strings.TrimSpace(s.name), strings.TrimSpace(s.newUID)
					s.modal = ""
					runTracker(s, action, func(ctx context.Context) (tracker.OKResult, error) {
						if action == "创建账号" {
							return client.AccountsCreate(ctx, uid, name)
						}
						return client.AccountsRename(ctx, key, name)
					}, nil)
				})
			})
		})
	})

}
