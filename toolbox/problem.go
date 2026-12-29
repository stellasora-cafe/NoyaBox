// SPDX-License-Identifier: MIT
package toolbox

import (
	"fmt"
	"net/url"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

const offerSummary = "默认关闭。仅在特定故障时发送系统、硬件、驱动和相关网络或补丁摘要，用于排障和匿名硬件统计。\n\n授权维护者可通过 ChatGPT 按问题 ID 查看完整自动报告。报告最多可读 30 天，匿名硬件统计长期保留。可随时关闭。"

const privacyDetail = `收集内容
• Windows 版本和架构、处理器、内存、显卡、显存、驱动和渲染方式
• 问题 ID、版本、区服、相关设置、故障类型、步骤、错误码和耗时
• 按需附磁盘空间、文件系统、下载量、网络错误、补丁模块和处理数量
不含 UID、账号、路径或凭据。硬件组合可能辨认出你的电脑。

用途与访问
开启后，仅在更新、下载、修复、补丁或网络出现特定故障时发送。
授权维护者可按问题 ID 将一份完整报告交给 ChatGPT 排障，不会自动转交。

保存与删除
报告最多可读 30 天，到期删除。可在「本地诊断」关闭发送或请求删除。
匿名硬件统计永久保留，可能公开汇总。关闭后停止新增，已有统计保留。`

// Only the fixed vocabulary, a bounded release and the public reference
// cross the browser boundary. Never interpolate error strings or queue data.
func issueURL(e d.Event, release string) string {
	if !d.ValidReference(e.IssueID) {
		return ""
	}
	if e.IssueRelease != "" {
		release = e.IssueRelease
	}
	if !stableTag.MatchString(release) || len(release) > 16 {
		release = "unknown"
	}
	r := e.Kind.Rule()
	q := url.Values{}
	q.Set("title", "[故障反馈] "+r.Code)
	q.Set("body", fmt.Sprintf("问题 ID：%s\n工具箱版本：%s\n故障分类：%s / %s\n\n请描述发生问题前的操作、预期与实际结果：\n\n这是公开页面。请勿附上诊断包、账号资料、路径或凭据。", e.IssueID, release, r.Stage, r.Code))
	return "https://github.com/" + releaseRepo + "/issues/new?" + q.Encode()
}

var openIssuePage = mygo.Shell.OpenExternal
var syntheticFailure func(*panel) // Assigned only in the isolated GUI smoke test.

func (p *panel) delivery(id string) string {
	_, _, _, items := p.reports.Status()
	for _, item := range items {
		if item.ID != id {
			continue
		}
		return deliveryLabel(item.State)
	}
	return "仅本机 · 未上传"
}

func deliveryLabel(state string) string {
	switch state {
	case "received":
		return "已接收 · 维护者可按问题 ID 查找"
	case "pending":
		return "待发送 · 可在本地诊断中取消"
	case "deleting":
		return "删除请求处理中"
	case "deleted":
		return "已删除"
	case "expired":
		return "已过期"
	case "uncertain":
		return "送达待确认 · 可在本地诊断中查看"
	case "cancelled":
		return "已取消 · 未上传"
	case "failed", "rejected":
		return "未接收 · 仅本机可查"
	}
	return "送达待确认"
}

func faultTip(e d.Event) string {
	if e.Patch != nil {
		switch e.Patch.Reason {
		case "no_backup":
			return "补丁备份缺失。请先还原原文件或修复游戏。"
		case "stale_patch":
			return "检测到旧补丁。请先还原，再安装新补丁。"
		case "bad_import":
			return "离线包无法读取。请重新选择完整的补丁包。"
		case "missing_package", "bad_length":
			return "基础包分片不可用。请稍后刷新补丁状态。"
		case "mismatch", "waiting_update":
			return "补丁与当前版本不匹配。请完成游戏更新后重新检查。"
		case "write_failed":
			return "补丁写入失败。请退出游戏并检查目录权限。"
		case "changed_original", "missing_original":
			return "原文件缺失或已修改。请先还原或修复游戏。"
		}
	}
	return e.Kind.Rule().Tip
}

func (p *panel) issueActions(e d.Event, release string) {
	ctx := ui.Current()
	clipboard := ctx.Clipboard()
	link := issueURL(e, release)
	if link == "" {
		return
	}
	copied := ui.NewSignal(false)
	actionButton("复制问题 ID").Key("copy-issue").OnClick(func() {
		clipboard.SetText(e.IssueID)
		copied.Set(true)
	})
	actionButton("提交 Issue").Key("open-issue").Tooltip("打开 GitHub 公开反馈页，确认后由你提交").OnClick(func() {
		if openIssuePage(link) != nil {
			p.notice = "无法打开浏览器，请复制问题 ID，到工具箱的 GitHub 仓库反馈。"
			p.status = p.notice
			p.publish()
		}
	})
	ui.Show(copied, func() { ui.Text("已复制") })
}
