// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	kindSignature  = d.Signature
	kindUpdateHash = d.UpdateHash
	kindRange      = d.BadRange
	kindReadback   = d.Readback
	kindRestore    = d.Restore
	historyLimit   = 80
)

type diagnosed struct {
	kind d.Kind
	error
}

func (e diagnosed) Unwrap() error { return e.error }
func replaceFailure(err error, update bool) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, syscall.Errno(32)):
		if update {
			return diagnosed{d.SwapBusy, err}
		}
		return diagnosed{d.ReplaceBusy, err}
	case errors.Is(err, syscall.Errno(5)):
		if update {
			return diagnosed{d.SwapDenied, err}
		}
		return diagnosed{d.ReplaceDenied, err}
	}
	return err
}

type diagnosticEvent struct{ Action string }
type reportUI struct {
	checkedPrompt, checkingPrompt, offerReady bool
	overlayBusy                               func() bool
	lastMinute                                int64
	lastRepair                                repairObservation
	blocked                                   map[launcherRegion]string
	reports                                   *d.Manager
	reportVersion, previewVersion             int
	current, selected                         d.Snapshot
	prompt                                    string
	preview                                   d.Bundle
	attached, shown                           bool
	notice                                    string
}

// syscall.Errno also implements net.Error on Windows, including access
// denied and sharing violations. Only transport errors imply offline failure.
func transportFailure(err error) bool {
	var u *url.Error
	var op *net.OpError
	var dns *net.DNSError
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &u) || errors.As(err, &op) || errors.As(err, &dns) || errors.As(err, &ne) && ne.Timeout()
}
func partialRepair(summary string, err error) error {
	wrapped := fmt.Errorf("%s\n热更层修复未完成：%w", summary, err)
	if errors.Is(err, context.Canceled) || transportFailure(err) {
		return wrapped
	}
	return diagnosed{d.PartialRepair, wrapped}
}

// Single outstanding callback. Never blocks the event thread or monitors other processes.
func (p *panel) watchWindow(ctx context.Context) {
	window := p.window
	if window == nil || p.reports == nil {
		return
	}
	go func() {
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		visible := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				start := time.Now()
				done := make(chan bool, 1)
				window.Update(func() {
					if ctx.Err() != nil || window.IsDestroyed() {
						done <- false
						return
					}
					shown := window.IsVisible() && !window.IsMinimized()
					p.observeNetwork()
					if shown {
						p.tryOffer()
					}
					elapsed := time.Since(start)
					if visible && shown && elapsed >= 5*time.Second && elapsed < time.Minute && p.prompt == "" && !p.confirmingWrite && p.alertTitle == "" && p.region.valid() {
						s := d.Snapshot{Release: currentToolboxVersion(), Event: d.Event{Kind: d.Stall, Op: "display", Region: string(p.region), Elapsed: d.Duration(elapsed)}}
						s.Identify()
						p.current = s
						p.reports.Record(s, 0)
					}
					done <- shown
				})
				select {
				case visible = <-done:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
}
func (p *panel) initReports() {
	if p.parent == nil || p.reports != nil {
		return
	}
	ctx := p.parent
	version, configured := currentToolboxVersion(), releaseBuild()
	if availabilityStub != nil && d.Endpoint == "https://test.invalid" {
		version, configured = "v0.0.2", true
	}
	p.reports = d.Open(ctx, p.dataDirectory, version, configured && toolboxAgreement.version == d.AgreementVersion, func() {
		p.render(ctx, func() {
			p.reportVersion++
			_, _, _, items := p.reports.Status()
			if len(items) > 0 {
				item := items[len(items)-1]
				if item.Pending && p.prompt == "" {
					p.status = "故障报告待发送，可在「本地诊断」中预览或取消。"
				}
			}
		})
	})
}

// Legacy call sites pass localized strings. They never enter persistent records.
func (p *panel) record(action, _ string) { p.recordRegion(p.region, action, "") }
func (p *panel) recordRegion(r launcherRegion, action, _ string) {
	p.history = append(p.history, diagnosticEvent{r.profile().label + " · " + action})
	if len(p.history) > historyLimit {
		p.history = p.history[1:]
	}
}

type operation struct {
	trace   *evidence.Trace
	snap    d.Snapshot
	epoch   uint64
	started time.Time
	limit   int
}

func (p *panel) beginReport(action string) operation {
	_, _, epoch, _ := p.reports.Status()
	op := map[string]string{installGame: "install", repairGame: "repair", updateGame: "update", "check": "check", "apply": "apply"}[action]
	if startsGame(action) {
		op = "launch"
	} else if isLocAction(action) {
		op = "patch"
	}
	if op == "" {
		op = "other"
	}
	return operation{nil, d.Snapshot{Event: d.Event{Op: op, Region: string(p.region), Elapsed: d.Unknown}, Release: currentToolboxVersion(), Installed: installedToolbox(), Directory: p.directory}, epoch, time.Now(), p.rateLimit}
}
func (o operation) finish(p *panel, err error, rate *downloadRate) {
	var decision *launchDecision
	var modified modifiedAssetsError
	if p.reports == nil || errors.Is(err, context.Canceled) || errors.As(err, &decision) || errors.As(err, &modified) {
		return
	}
	e := &o.snap.Event
	e.Elapsed = d.Duration(time.Since(o.started))
	var cause diagnosed
	offline := transportFailure(err)
	switch {
	case err == nil:
		e.Kind = d.Finish
	case errors.As(err, &cause):
		e.Kind = cause.kind
	case errors.Is(err, syscall.Errno(112)):
		e.Kind = d.Space
	case offline:
		e.Kind = d.Network
	case e.Op == "launch":
		e.Kind = d.Launch
	case e.Op == "patch":
		e.Kind = d.Patch
	}
	if o.trace != nil {
		a := o.trace.Snapshot()
		var fault *evidence.PatchError
		if errors.As(err, &fault) {
			a = fault.Evidence
		}
		if e.Op == "repair" && a.Repair != "" && a.Repair != "unknown" {
			p.lastRepair = repairObservation{launcherRegion(e.Region), o.snap.Directory, a.Repair, time.Now()}
		}
		if e.Op == "patch" || e.Op == "repair" && (a.Stage == "repair_pre" || a.Stage == "repair_post" || a.Stage == "hotfix" || a.Stage == "repair_base" && !e.Kind.Remote()) {
			if e.Kind == d.PartialRepair {
				p.reports.Record(d.Snapshot{Event: d.Event{Kind: d.PatchSummary, Op: "repair", Region: e.Region, Elapsed: e.Elapsed, Patch: &a}}, 0)
			} else {
				e.Patch = &a
				e.Kind = d.PatchSummary
				if err == nil {
					e.Kind = d.PatchSuccess
				} else if a.Failed() && !offline {
					e.Kind = d.PatchFailure
				}
			}
		}
	}
	if e.Kind.Rule().Family == "app.update" {
		e.Region = ""
	} else if e.Op == "check" || e.Op == "apply" {
		e.Op = "other"
	}
	if e.Kind.Rule().Family == "game.transfer" && rate != nil {
		e.Limit = d.Number(o.limit)
		if o.limit == 0 {
			e.Limit = "off"
		}
		e.Resume = []string{"none", "accepted206", "restart200", "mixed"}[rate.resume.Load()]
		if e.Kind == d.BadRange {
			e.Resume = "bad_range"
		}
		e.Source = []string{"unknown", "primary", "backup", "both"}[rate.sources.Load()]
		e.Retries = []string{"0", "1", "2_3", "2_3", "4_plus"}[min(4, rate.retries.Load())]
	}
	if !e.Valid() {
		return
	}
	if err == nil && e.Patch != nil {
		p.current = o.snap
	}
	if err != nil {
		o.snap.Identify()
		p.current = o.snap
		if !p.shown && !p.reports.Preferences().NoPrompt && p.prompt == "" && p.alertTitle == "" && !p.confirmingWrite && p.launchDecision == nil && p.window != nil && p.window.IsVisible() && !p.window.IsMinimized() && (!p.region.valid() || e.Region == "" || e.Region == string(p.region)) {
			p.shown = true
			p.selected = o.snap
			p.prompt = "fault"
			p.reportVersion++
		}
	}
	p.reports.Record(o.snap, o.epoch)
}
func (p *panel) accountFailure(region string) {
	if !ValidRegion(region) {
		return
	}
	snap := d.Snapshot{Event: d.Event{Kind: d.Account, Region: region, Op: "sync", Elapsed: d.Unknown}, Release: currentToolboxVersion()}
	snap.Identify()
	p.current = snap
	p.reports.Record(snap, 0)
}
func (p *panel) diagnosticText() string {
	var out strings.Builder
	out.WriteString("尘沙工具箱 · 本地诊断 · " + p.regionLabel() + "\n")
	if p.reports != nil {
		events := p.reports.Recent()
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
			if d.ValidReference(e.IssueID) {
				fmt.Fprintf(&out, "问题 ID  %s\n", e.IssueID)
			}
			fmt.Fprintf(&out, "%s  %s %s · %s\n", time.Unix(e.At, 0).Format("01-02 15:04"), previewLabel(e.Region), historyCaption(e), previewLabel(e.Elapsed))
		}
	}
	if p.reports == nil || len(p.reports.Recent()) == 0 {
		return out.String() + "暂无故障记录。"
	}
	return out.String()
}
func (p *panel) reportChange() { p.reportVersion++; p.publish() }
func (p *panel) closeReport() {
	p.previewVersion++
	p.preview = nil
	p.attached = false
	p.prompt = ""
	p.reportChange()
}
func (p *panel) exportDiagnostics() {
	p.selected = p.current
	if p.selected.Event.Op == "" && p.reports != nil {
		events := p.reports.Recent()
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Kind != d.Finish {
				p.selected = d.Snapshot{Event: events[i], Release: currentToolboxVersion()}
				break
			}
		}
	}
	if p.selected.Event.Op == "" {
		p.selected = p.beginReport("").snap
		p.selected.Event.Kind = d.Finish
	}
	p.prompt = "export"
	p.reportChange()
}
func (p *panel) makePreview(hardware, attach bool) {
	snap := p.selected
	if snap.Event.Kind == d.Pressure {
		snap.Event.Kind = d.Traffic
		_, snap.Network = evidence.Traffic.Summary(p.reportLimit(), false)
	}
	var uid string
	if attach && snap.Event.Kind == d.Account && snap.Event.Region == p.campState.MismatchRegion {
		uid = p.campState.MismatchUID
	}
	if p.window != nil {
		snap.Window = p.window.NativeHandle()
	}
	p.attached = uid != ""
	p.prompt = "loading"
	p.previewVersion++
	seq := p.previewVersion
	p.reportChange()
	ctx := p.parent
	go func() {
		snap.Installed = installedToolbox()
		bundle, err := snap.Manual(uid, hardware)
		p.render(ctx, func() {
			if seq != p.previewVersion {
				return
			}
			p.preview = bundle
			p.prompt = "preview"
			if err != nil {
				p.prompt = ""
				p.notice = "生成诊断包失败。"
			}
			p.reportVersion++
		})
	}()
}
func (p *panel) savePreview() {
	b := p.preview
	raw, err := b.ZIP()
	if err != nil {
		return
	}
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: p.window, Title: "保存诊断包", DefaultPath: "NoyaBox-diagnostics.zip", Filters: []mygo.FileFilter{{Name: "诊断包", Extensions: []string{"zip"}}}})
	if err == nil && path == "" {
		return
	}
	if err == nil {
		err = os.WriteFile(path, raw, 0600)
	}
	p.notice = "已保存到本机，未上传。"
	if err != nil {
		p.notice = "保存失败，请检查目录权限和可用空间。"
	}
	p.status = p.notice
	p.closeReport()
}
func (p *panel) setReports(on bool) {
	if p.reports == nil {
		return
	}
	if err := p.reports.Set(on); err != nil {
		p.notice = "发送已暂停。请检查目录写入权限后重新设置。"
	} else {
		p.notice = "已关闭，待发报告已清空。"
		if on {
			p.notice = "已开启，仅发送之后发生的指定故障。"
		}
	}
	p.closeReport()
}
func (p *panel) reportDialog() {
	ctx := ui.Current()
	active := ctx.WindowActive()
	p.overlayBusy = func() bool {
		return (!active.Get() && availabilityStub == nil) || ctx.FocusInOverlay() || ctx.PopoverMenuOpen()
	}
	v := p.signals
	ui.Dynamic(func() {
		v.reportVersion.Get()
		mode := p.prompt
		if mode == "" {
			return
		}
		title, body, label := "故障诊断", "", ""
		var yes func()
		switch mode {
		case "consent", "disclosure":
			title = "帮助改进尘沙工具箱"
			body = offerSummary
			if mode == "disclosure" {
				title = "诊断报告详情"
				body = reportDetails(d.Disclosure)
			}
			label = "开启诊断（推荐）"
			yes = func() { p.setReports(true) }
		case "fault", "reference", "export":
			e := p.selected.Event
			r := e.Kind.Rule()
			if mode == "export" {
				title = "导出诊断包"
				if e.Kind != d.Finish {
					body = faultTip(e) + patchSummary(e) + "\n\n"
				}
				body += hardwareNotice + "\n可在预览时移除硬件明细。"
				if e.Kind == d.Account {
					body = r.Tip + "\n仅包含账号匹配摘要。可在预览时选择附上 UID。"
				}
				label = "预览诊断包"
				yes = func() { p.makePreview(true, false) }
			} else {
				title = "操作未完成"
				if mode == "reference" {
					title = "问题详情"
				}
				body = faultTip(e)
				if r.Win32 > 0 {
					body += fmt.Sprintf("（Windows %d）", r.Win32)
				}
				if mode == "fault" {
					label = "导出诊断包"
					yes = func() { p.prompt = "export"; p.reportChange() }
				}
			}
			if d.ValidReference(e.IssueID) {
				body += "\n\n问题 ID  " + e.IssueID + "\n" + p.delivery(e.IssueID)
				if mode == "fault" || mode == "reference" {
					body += "\n\n" + feedbackRoute + "\n" + feedbackTip
				}
			}
		case "loading":
			body = "正在生成本次摘要…"
		case "preview", "pending":
			title = "已取消发送"
			body = reportPreview(p.preview)
			if mode == "preview" {
				title = "诊断包预览"
				body = "诊断包仅供排查，请勿公开分享。\n" + body
				label = "只保存到本机"
				yes = p.savePreview
			}
		}
		t, ctx := p.skin(), ui.Current()
		p.animatedModal(p.closeReport, t, func() {
			ui.Column().Style(s.Width(func() float32 { return min(580, ctx.Size().Get().Width-96) }), s.Gap(12)).Children(func() {
				ui.Text(title).Style(s.FontSize(19), s.FontWeight(s.Bold))
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(func() float32 { return max(80, ctx.Size().Get().Height-260) })).Children(func() { ui.Text(body).Style(s.Width(s.Fill), s.FontSize(14), s.TextColor(t.Text)).Selectable() })
				if mode == "consent" || mode == "disclosure" {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
						if mode == "consent" {
							actionButton("了解详情").Key("report-details").OnClick(func() { p.prompt = "disclosure"; p.reportChange() })
						} else {
							actionButton("返回摘要").Key("report-back").OnClick(func() { p.prompt = "consent"; p.reportChange() })
						}
						p.aboutLink("noyabox-review-privacy", "隐私政策", toolboxAgreement.link("privacy"))
						if mode == "disclosure" {
							p.aboutLink("report-recipients", "第三方服务", toolboxAgreement.link("third-parties")+"#diagnostic-provider")
						}
					})
				}
				if (mode == "fault" || mode == "reference" || mode == "export") && d.ValidReference(p.selected.Event.IssueID) {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() { p.issueActions(p.selected.Event, p.selected.Release) })
				}
				if mode == "preview" {
					if p.selected.Event.Kind == d.Account {
						if p.campState.MismatchUID != "" && p.campState.MismatchRegion == p.selected.Event.Region {
							enabled := ui.NewSignal(p.attached)
							checkBox(enabled, "仅本次附上区服和 UID，与问题关联").Key("diagnostic-uid")
							// Watch also runs on mount. Rebuilding a checked preview
							// must not start another generation of that same bundle.
							ui.Watch(enabled.Get, func(next, _ bool) {
								if next != p.attached {
									p.makePreview(false, next)
								}
							})
						}
					} else {
						actionButton("移除硬件明细").OnClick(func() { p.makePreview(false, false) })
					}
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Spacer()
					if mode == "consent" || mode == "disclosure" {
						actionButton("暂不开启").Key("report-decline").OnClick(func() {
							if p.reports.Decline() != nil {
								p.notice = "未能保存选择，上报保持关闭。"
							}
							p.closeReport()
						})
						primaryButton(label).Key("report-accept").OnClick(yes)
						return
					}
					actionButton("关闭").Key("report-cancel").OnClick(p.closeReport)
					if yes != nil {
						primaryButton(label).Key("report-confirm").OnClick(yes)
					}
				})
			})
		})
	})
}

const hardwareNotice = "包含系统、处理器、内存、显卡和驱动，按需附磁盘或显示信息。"

func (p *panel) diagnosticsView() {
	t, v := p.skin(), p.signals
	ui.ScrollView().Key("history").Style(s.Width(s.Fill), s.MinHeight(0), s.Grow(1)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(16), s.Padding(4, 8)).Children(func() {
			ui.Dynamic(func() {
				v.reportVersion.Get()
				ready, on, _, list := p.reports.Status()
				settingCard(t, iconRecords, "诊断遥测", func() {
					detail := "仅在特定故障时发送。报告最多可读 30 天，匿名硬件统计长期保留。"
					if !ready {
						detail = "当前版本仅支持导出到本机。"
					}
					settingLine("自动发送故障报告", detail, func() {
						if syntheticFailure != nil {
							actionButton("模拟故障").Key("report-fixture").OnClick(func() { syntheticFailure(p) })
						}
						if on {
							actionButton("关闭并清空待发").Key("reports-off").OnClick(func() { p.setReports(false) })
						} else {
							actionButton("了解并开启").Key("reports-on").Disabled(!ready || p.checkingPrompt).OnClick(func() { p.checkOffer(true) })
						}
					})
					if p.notice != "" {
						ui.Text(p.notice).Style(s.Width(s.Fill))
					}
					for i := len(list) - 1; i >= 0; i-- {
						item := list[i]
						name := map[string]string{"pending": "待发送", "cancelled": "已取消", "received": "已接收", "deleting": "删除中", "deleted": "已删除", "uncertain": "结果待确认", "rejected": "未接收", "expired": "已过期", "failed": "发送失败"}[item.State]
						if name == "" {
							name = "结果待确认"
						}
						settingLine(time.Unix(item.Created, 0).Format("01-02 15:04")+" · "+name, "问题 ID  "+item.ID, func() {
							if d.ValidReference(item.ID) {
								actionButton("问题详情").OnClick(func() {
									p.selected = d.Snapshot{Event: d.Event{Kind: item.Kind, IssueID: item.ID}, Release: item.Release}
									p.prompt = "reference"
									p.reportChange()
								})
							}
							if item.Pending {
								actionButton("取消并预览").OnClick(func() {
									p.preview = p.reports.Take(item.Created)
									if p.preview != nil {
										p.prompt = "pending"
									}
									p.reportChange()
								})
							}
							if item.Deletable && item.State != "deleting" {
								actionButton("请求删除").OnClick(func() {
									if p.reports.Act(item.Created, true) != nil {
										p.notice = "未能保存删除请求。"
									}
									p.reportChange()
								})
							}
						})
					}
				})
			})
			ui.Dynamic(func() {
				v.reportVersion.Get()
				if p.reports == nil {
					return
				}
				pref := p.reports.Preferences()
				apply := func() {
					if p.reports.Configure(pref) != nil {
						p.notice = "未能保存本机诊断偏好。"
					}
					p.reportChange()
				}
				settingLine("在本机保存摘要", "关闭将清空本机记录，不会改变遥测选择。", func() {
					actionButton(map[bool]string{true: "启用记录", false: "停止记录"}[pref.NoLog]).OnClick(func() { pref.NoLog = !pref.NoLog; apply() })
				})
				settingLine("出错时主动提示", "关闭后仍可手动导出。", func() {
					actionButton(map[bool]string{true: "开启提示", false: "关闭提示"}[pref.NoPrompt]).OnClick(func() { pref.NoPrompt = !pref.NoPrompt; apply() })
				})
			})
			settingCard(t, iconRecords, "本机摘要", func() {
				settingLine("网络诊断", "只统计工具箱最近的网络请求。", func() {
					actionButton("预览网络摘要").Key("report-network").OnClick(func() {
						_, stats := evidence.Traffic.Summary(p.reportLimit(), false)
						p.selected = d.Snapshot{Release: currentToolboxVersion(), Network: stats, Event: d.Event{Kind: d.Traffic, Op: "network", Elapsed: d.Unknown}}
						p.prompt = "export"
						p.reportChange()
					})
				})
				settingLine("本机保留 7 天", "仅导出所选记录。", func() {
					actionButton("排查显示问题").OnClick(func() {
						p.selected = p.beginReport("").snap
						p.selected.Event.Kind = d.Display
						p.selected.Event.Op = "display"
						p.prompt = "export"
						p.reportChange()
					})
					actionButton("清除记录").OnClick(func() {
						if p.reports != nil {
							p.reports.Clear()
						}
						p.current = d.Snapshot{}
						p.reportChange()
					})
				})
				ui.Dynamic(func() {
					v.reportVersion.Get()
					if p.reports == nil {
						return
					}
					events := p.reports.Recent()
					shown := 0
					for i := len(events) - 1; i >= 0 && shown < 5; i-- {
						e := events[i]
						if e.Kind == d.Finish {
							continue
						}
						shown++
						detail := time.Unix(e.At, 0).Format("01-02 15:04") + " · " + previewLabel(e.Region)
						if d.ValidReference(e.IssueID) {
							detail += " · " + e.IssueID
						}
						settingLine(historyCaption(e), detail, func() {
							actionButton("预览").Key(fmt.Sprintf("history-%d", i)).OnClick(func() {
								p.selected = d.Snapshot{Event: e, Release: currentToolboxVersion()}
								p.prompt = "export"
								p.reportChange()
							})
						})
					}
				})
				ui.Text(v.diagnostic).Style(s.Width(s.Fill), s.FontSize(13)).Selectable()
			})
		})
	})
}
