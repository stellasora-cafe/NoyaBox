// SPDX-License-Identifier: MIT
package toolbox

import (
	"fmt"
	"net/url"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

const feedbackRoute = "工具箱问题请向星塔咖啡厅反馈，勿联系游戏官方。"
const feedbackTip = "提交 Issue 或在 QQ 群反馈时，请附上问题 ID。"

const offerSummary = "开启后，工具箱会在发生特定故障时发送诊断报告，用于问题排查和匿名硬件统计。你可以随时在设置中关闭。"

const privacyDetail = `报告包含
• 系统版本、处理器、内存、显卡和驱动
• 工具箱和游戏版本、区服、相关设置
• 故障类型、步骤、耗时及相关磁盘、网络或补丁摘要

授权维护者可查看诊断报告，并按需使用第三方服务辅助排查故障。

报告最多可读 30 天，匿名硬件统计长期保留。
可在「本地诊断」关闭上报或申请删除报告。`

// Bind consent to the full reviewed release notice. Only this exact notice
// has a matching short presentation. Never silently hide a changed disclosure.
const reviewedNotice = "星塔咖啡厅玩家团队（hello@stellasora.cafe）运营。诊断默认关闭，需单独同意，旧授权不沿用。自动上传的脱敏故障报告用于排障和匿名硬件统计。仅授权维护者可查看，并可主动按问题 ID 将对应的一份完整报告交给第三方 AI 排障，不自动转交。全球接入，亚太存储，可能跨境。团队最多可读 30 天，备份清理可能延后，安全日志另存。匿名计数永久保留。可在本地诊断关闭或申请删除。"
const shortNotice = "星塔咖啡厅玩家团队 · hello@stellasora.cafe · 存于亚太地区，可能跨境处理。"

func reportDetails(notice string) string {
	if notice == reviewedNotice {
		notice = shortNotice
	}
	return privacyDetail + "\n\n" + notice
}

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
	actionButton("提交 Issue").Key("open-issue").Tooltip("打开公开反馈页，由你确认提交").OnClick(func() {
		if openIssuePage(link) != nil {
			p.notice = "无法打开浏览器，请复制问题 ID 向星塔咖啡厅反馈。"
			p.status = p.notice
			p.publish()
		}
	})
	ui.Show(copied, func() { ui.Text("已复制") })
}
