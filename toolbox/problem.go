// SPDX-License-Identifier: MIT
package toolbox

import (
	"fmt"
	"net/url"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

const offerSummary = "默认关闭。仅在指定故障时发送系统硬件、驱动和必要的网络或补丁摘要，帮助排查问题。\n\n报告加密保存，限授权维护者查看，最多 30 天。匿名硬件统计长期保留，可能公开汇总结果。可随时在设置中关闭。"

const privacyDetail = "仅报告工具箱更新、下载与修复、补丁阻断和异常后台请求。含随机问题 ID、版本、区服、阶段、错误分类、配置与耗时。\n\n" + hardwareNotice + "\n\n补丁摘要含模块、构建版本、清单与分片状态、文件计数。网络摘要仅含本工具箱一类异常请求的数量、字节、并发、耗时、速率、缓存与失败计数。不读取其他应用流量，不含 UID、文件路径或凭据。\n\n更新签名或回滚失败可单次触发，其余需 30 分钟内重复异常。24 小时最多两份，7 天最多五份。待发至少 60 秒，可取消，最多重试至 24 小时。\n\nCloudflare 接入时会接触来源 IP。Worker 在内存校验明文，再加密存入私有 R2。仅星塔咖啡厅维护团队的授权维护者可解密，最多可读 30 天。在「设置 → 本地诊断」可关闭、取消待发或单独请求删除已发送报告。旧报告仍按原期限到期。\n\n开启诊断遥测同时同意匿名硬件统计，用于了解常见配置和分享趣味统计。不增加上传。只从开启后成功接收的合格故障样本分别累计显卡型号、CPU 系列、内存和显存区间，统计表不保留组合或标识。匿名计数永久保留。关闭后不再发送新报告或贡献统计，已在途的报告可能送达。撤回或删除报告不会减去已计入的匿名数量。每 50 份刷新一次，至少 10 份才显示，向下取整至十位。可能公开汇总结果，同一设备可能多次报错，数量不代表玩家人数。\n\n问题 ID 仅关联单次故障。若你在 GitHub 公开发帖，维护者可将帖子与收到的报告对应。打开 Issue 页面会将预填内容交给 GitHub，不会自动发帖。"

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
		switch item.State {
		case "received":
			return "已接收 · 授权维护者可凭 ID 定位报告"
		case "pending":
			return "待发送 · 尚未确认接收，可在设置中取消"
		case "deleting":
			return "删除请求处理中"
		case "deleted":
			return "已删除 · 服务端无法查阅"
		case "expired":
			return "已过期 · 服务端无法查阅"
		case "uncertain":
			return "送达未确认 · 请在设置中查看或请求删除"
		case "cancelled":
			return "已取消 · 未上传"
		case "failed", "rejected":
			return "未接收 · 服务端查不到此报告"
		}
	}
	return "仅本机 · 未上传，服务端查不到此报告"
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
