// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/ss-cafe-tool/tracker"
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
func pathBox(c *ui.Context, label, path string) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted)
		ui.Text(c, path).FontSize(13).FillWidth().Selectable().Padding(8, 12, 8, 12).Radius(10).Background(paletteOf(t).sunken)
	})
}

func (s *trackerController) dataView(c *ui.Context) {
	t := c.Theme()
	a := s.app.Summary
	card(c).FillWidth().Children(func() {
		sectionTitle(c, "归档信息")
		ui.Grid(c).FillWidth().Columns(4).Gap(10).Children(func() {
			for _, v := range [][2]string{
				{"招募记录", fmt.Sprintf("%d 抽", a.Pulls)},
				{"记录组", fmt.Sprintf("%d 组", a.Groups)},
				{"最早记录", recordDate(a.FirstTime)},
				{"最近记录", recordDate(a.LastTime)},
			} {
				ui.Column(c).Padding(10, 14, 10, 14).Gap(3).Radius(10).Background(paletteOf(t).sunken.Alpha(.75)).Children(func() {
					ui.Text(c, v[0]).FontSize(12).TextColor(t.TextMuted)
					ui.Text(c, v[1]).FontSize(17).Bold().FontFeatures("tnum").SingleLine()
				})
			}
		})
	})
	ui.Grid(c).FillWidth().Columns(2).Gap(14).Children(func() {
		card(c).MinWidth(0).Children(func() {
			sectionTitle(c, "档案文件")
			if s.app.ArchivePath != "" {
				pathBox(c, "当前归档", s.app.ArchivePath)
			}
			trackerRow(c, func() {
				ui.Button(c, "导入 JSON / CSV").Disabled(s.busy).OnClick(func() { s.pickRecords(false) })
				ui.Button(c, "导出 JSON / CSV").Disabled(s.busy).OnClick(func() { s.pickRecords(true) })
			})
		})
		card(c).MinWidth(0).Children(func() {
			sectionTitle(c, "分享与备份")
			trackerRow(c, func() {
				ui.Button(c, "生成分享文件").Disabled(s.busy).OnClick(func() {
					uid, client := s.app.Summary.UID, s.client
					runTracker(s, "生成分享文件", func(ctx context.Context) (tracker.PathResult, error) { return client.RecordsShare(ctx, uid) }, s.savedPath)
				})
				ui.Button(c, "备份归档").Disabled(s.busy).OnClick(func() {
					if s.client != nil {
						runTracker(s, "备份归档", s.client.ArchiveBackup, s.savedPath)
					}
				})
			})
			pathBox(c, "输出目录", s.output)
			trackerRow(c, func() {
				ui.Button(c, "打开输出目录").OnClick(func() { s.openPath(s.output) })
				if s.folder != "" && s.folder != s.output {
					ui.Button(c, "打开文件所在目录").OnClick(func() { s.openPath(s.folder) })
				}
			})
		})
	})
}

func (s *trackerController) accountsView(c *ui.Context) {
	t := c.Theme()
	pal := paletteOf(t)
	trackerCardBody(c, func() {
		trackerRow(c, func() {
			sectionTitle(c, "账号管理")
			ui.Spacer(c)
			ui.PrimaryButton(c, "创建账号").Disabled(s.busy).OnClick(func() {
				s.modal = "创建账号"
				s.name = ""
				s.newUID = ""
			})
		})
		for _, a := range s.app.Accounts {
			active := a.Key == s.app.ActiveAccount
			row := ui.Row(c.Key("account-"+a.Key)).FillWidth().AlignItems(ui.Center).Gap(12).Padding(8, 10, 8, 10).Radius(12)
			if active {
				row.Background(pal.accentSoft)
			} else {
				row.Border(1, pal.line)
			}
			row.Children(func() {
				portraitTile(c, nil, avatarRound, accountLabel(a), 36, ui.Transparent)
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, accountLabel(a)).FontSize(14).Bold().SingleLine().Ellipsis("…")
						if active {
							pill(c, "当前", pal.accent)
						}
					})
					uid := a.UID
					if uid == "" {
						uid = "未设置 UID"
					}
					ui.Text(c, uid).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
				})
				ui.Button(c, "切换").Disabled(s.busy || active).OnClick(func() { s.switchAccount(a.Key) })
				ui.Button(c, "重命名").Disabled(s.busy).OnClick(func() {
					s.account = a.Key
					s.name = a.Name
					s.modal = "重命名"
				})
				ui.Button(c, "合并").Disabled(s.busy || len(s.app.Accounts) < 2).OnClick(func() {
					s.account = a.Key
					s.target = ""
					s.modal = "合并账号"
				})
				ui.Button(c, "删除").Disabled(s.busy || len(s.app.Accounts) < 2).OnClick(func() {
					s.account = a.Key
					s.modal = "删除账号"
					s.confirm = true
				})
			})
		}
	})
	ui.Grid(c).FillWidth().Columns(2).Gap(14).Children(func() {
		card(c).MinWidth(0).Children(func() {
			sectionTitle(c, "账号 UID")
			ui.TextInput(c, &s.editUID).FillWidth().Placeholder("游戏 UID")
			trackerRow(c, func() {
				ui.Button(c, "保存 UID").Disabled(s.busy).OnClick(func() {
					uid, client := strings.TrimSpace(s.editUID), s.client
					runTracker(s, "保存 UID", func(ctx context.Context) (tracker.UIDResult, error) { return client.UIDSave(ctx, uid) }, func(r tracker.UIDResult) string {
						s.editUID = r.UID
						return "已保存 UID " + r.UID
					})
				})
				ui.Button(c, "读取游戏 UID").Disabled(s.busy || s.pid == 0).OnClick(func() {
					pid, client := s.pid, s.client
					runTracker(s, "读取 UID", func(ctx context.Context) (tracker.UIDResult, error) { return client.UIDRead(ctx, pid) }, func(r tracker.UIDResult) string {
						s.editUID = r.UID
						return "游戏 UID " + r.UID
					})
				})
			})
		})
		card(c).MinWidth(0).Children(func() {
			sectionTitle(c, "服务器与偏好")
			trackerRow(c, func() {
				s.serverSelect(c)
				ui.Button(c, "同步资源").Disabled(s.busy).OnClick(func() {
					client := s.client
					runTracker(s, "同步资源", func(ctx context.Context) (tracker.ResourcesSyncResult, error) {
						return client.ResourcesSync(ctx, false)
					}, trackerSyncMessage)
				})
			})
			s.bestCFControls(c)
		})
		card(c).MinWidth(0).ColumnSpan(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				sectionTitle(c, "引擎运行信息")
				ui.Spacer(c)
				if s.source != "" {
					pill(c, s.source, pal.accent)
				}
				if s.app.Version != "" {
					pill(c, "版本 "+s.app.Version, pal.well)
				}
			})
			ui.Grid(c).FillWidth().Columns(2).Gap(10).Children(func() {
				pathBox(c, "输出目录", s.output)
				pathBox(c, "归档路径", s.app.ArchivePath)
			})
			trackerRow(c, func() {
				ui.Button(c, "打开输出目录").OnClick(func() { s.openPath(s.output) })
				ui.Button(c, "重启引擎").Disabled(s.busy).OnClick(s.start)
				ui.Button(c, trackerNoticesTitle).OnClick(func() { s.modal = trackerNoticesTitle })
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

func (s *trackerController) bestCFControls(c *ui.Context) {
	network, host := s.p.cloud, s.bestCFHost
	enabled := network.enabled.Load()
	ui.Checkbox(c.Key("tracker-bestcf"), &enabled, "Cloudflare 优选 IP").OnChange(func() {
		if err := network.setEnabled(enabled); err != nil {
			s.status = "保存网络设置失败：" + err.Error()
		}
	})
	if !enabled {
		return
	}
	if host == "" {
		ui.Text(c, "当前资源地址未启用优选 IP").FontSize(12)
		return
	}
	status := network.selector.Status(host)
	label := "同步时自动测速"
	if status.ActiveIP != "" {
		label = fmt.Sprintf("%s · %d ms", status.ActiveIP, status.LatencyMS)
	}
	trackerRow(c, func() {
		ui.Text(c, label).FontSize(12)
		ui.Button(c, "切换节点").Disabled(s.probingBestCF || len(status.Candidates) < 2).OnClick(func() {
			network.selector.Rotate(host)
		})
		title := "重新测速"
		if s.probingBestCF {
			title = "测速中…"
		}
		ui.Button(c, title).Disabled(s.probingBestCF || s.session == nil).OnClick(func() {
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

func (s *trackerController) accountDialogs(c *ui.Context) {
	if s.modal == "" {
		return
	}
	if s.modal == trackerNoticesTitle {
		s.p.messageModal(c.Key("tracker-notices"), trackerNoticesTitle, tracker.ThirdPartyNotices, "", func(bool) {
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
		s.p.messageModal(c.Key("account-confirm"), action, message, "确认"+action, func(accepted bool) {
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
	open := true
	s.p.animatedModal(c, &open, c.Theme(), func() {
		ui.Column(c).Width(420).Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, action).FontSize(20).Bold()
				ui.Spacer(c)
				ui.Button(c, "×").Label("关闭账号表单").OnClick(func() { s.modal = "" })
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
				ui.Select(c, &selected, options).OnChange(func() {
					for _, a := range s.app.Accounts {
						if accountLabel(a) == selected {
							s.target = a.Key
							return
						}
					}
				})
			} else {
				ui.TextInput(c, &s.name).Placeholder("账号名称")
				if action == "创建账号" {
					ui.TextInput(c, &s.newUID).Placeholder("UID（可选）")
				}
			}
			trackerRow(c, func() {
				ui.Spacer(c)
				ui.Button(c, "取消").OnClick(func() { s.modal = "" })
				disabled := strings.TrimSpace(s.name) == ""
				if action == "合并账号" {
					disabled = s.target == ""
				}
				ui.PrimaryButton(c, "继续").Disabled(disabled).OnClick(func() {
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
	if !open {
		s.modal = ""
	}
}
