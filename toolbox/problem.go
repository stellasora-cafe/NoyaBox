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
const feedbackTip = "请附问题 ID 向星塔咖啡厅反馈（Issue 或 QQ 群），勿联系游戏官方。"

const offerSummary = "首次开启即发送一次硬件摘要，用于匿名统计。特定故障时会发送脱敏报告用于排障，可随时在设置中关闭。"

const privacyDetail = `• 首次开启　处理器系列、显卡型号、内存和显存分档
• 故障报告　系统、硬件及驱动、版本、区服和设置
• 故障、耗时及磁盘、网络或补丁摘要

授权维护者可查看报告，按需借助第三方服务排障。
报告最多可读 30 天，匿名硬件统计长期保留。

关闭或申请删除　设置 → 本地诊断`

// Bind consent to the reviewed release. Never shorten a custom notice.
const reviewedNotice = "首次开启即发送一次硬件摘要用于匿名统计，特定故障时发送脱敏报告。授权维护者可借助第三方服务排障。可随时关闭或申请删除报告。" + shortNotice
const shortNotice = "星塔咖啡厅玩家团队 · hello@stellasora.cafe · 亚太存储，可能跨境"

func reportDetails(notice string) string {
	if notice == reviewedNotice {
		notice = shortNotice
	}
	return privacyDetail + "\n" + notice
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
