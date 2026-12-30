// SPDX-License-Identifier: MIT
package toolbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

// Render the actual values from the already-built bundle. Never probe hardware
// again for the preview or hide optional identity fields behind a scroll.
func reportPreview(bundle d.Bundle) string {
	sections := map[string]string{"application.log": "日常日志", "manifest.json": "报告", "fault.json": "故障摘要", "system.json": "系统与硬件", "launcher.json": "工具箱设置", "timeline.json": "处理过程", "identity.json": "本次附带的身份"}
	var out strings.Builder
	// Show any attached identity first so it is visible before saving.
	for _, identity := range []bool{true, false} {
		for _, doc := range bundle {
			if (doc.Name == "identity.json") != identity {
				continue
			}
			if doc.Name == "summary.txt" {
				out.Write(doc.Content)
				continue
			}
			dec := json.NewDecoder(bytes.NewReader(doc.Content))
			dec.UseNumber()
			var value any
			if dec.Decode(&value) != nil {
				return "无法预览此报告。"
			}
			if m, ok := value.(map[string]any); ok && doc.Name == "manifest.json" {
				delete(m, "entries")
				delete(m, "policy")
				delete(m, "schema")
			}
			out.WriteString("\n" + sections[doc.Name] + "\n")
			previewValue(&out, value, "")
		}
	}
	return strings.TrimSpace(out.String())
}

var previewFields = map[string]string{
	"causes": "异常链", "trace": "追踪 ID", "stack": "调用栈", "type": "错误类型", "message": "错误信息", "parent": "上级", "result": "结果", "offset_ms": "相对毫秒", "duration_ms": "耗时毫秒", "at_ms": "时间戳", "redacted": "脱敏数", "truncated": "截断数", "dropped": "省略事件", "file": "文件", "path": "相对路径", "expected": "预期值", "actual": "实际值",
	"kind": "报告类型", "release": "工具箱版本", "family": "分类", "issue_id": "问题 ID", "occurrences": "次数", "stage": "步骤", "code": "错误分类", "win32": "Windows 错误码",
	"cpu": "处理器", "model": "型号", "cores": "核心数", "threads": "线程数", "ram_mib": "内存（MiB）", "arch": "架构", "build": "系统构建号", "windows": "Windows 版本", "gpus": "显卡", "gpu_scan": "显卡识别", "renderer": "渲染方式", "render_slot": "使用中的显卡序号", "dedicated_mib": "显存（MiB）", "vendor": "厂商", "driver_umd": "驱动版本",
	"volume": "磁盘", "fs": "文件系统", "role": "用途", "drive": "类型", "capacity_gib": "容量（GiB）", "free_gib": "可用空间（GiB）", "display": "显示", "dpi": "缩放（DPI）", "width_px": "宽度（像素）", "height_px": "高度（像素）",
	"distribution": "安装方式", "op": "操作", "region": "区服", "uid": "UID", "source": "来源", "resume": "续传", "retries": "再次请求次数", "phase": "阶段", "state": "结果", "elapsed": "耗时",
	"network": "网络", "requests": "请求数", "bytes": "下载字节数", "category": "类别", "peak": "最高并发数", "max_duration": "最长耗时", "peak_rate": "峰值速率", "limit_mib": "限速（MiB/s）", "http": "响应（成功、跳转、404、429、其他客户端错误、服务异常、其他）", "failures": "失败（解析、连接、超时、其他）", "cache": "缓存（命中、未命中、无效）",
	"patch": "补丁", "game": "游戏版本", "client": "客户端版本", "resource": "资源版本", "local": "本机", "remote": "线上", "package": "基础包", "revision": "修订号", "hotfix": "热更", "probe": "检查", "lookup": "查找", "manifest_http": "清单响应", "parts_http": "分包响应", "reason": "原因", "before": "处理前", "after": "处理后", "repair": "修复", "selected": "选择", "modules": "模块", "targets": "目标", "counts": "文件数", "candidates": "候选", "missing": "缺失", "present": "已有", "written": "写入", "restored": "还原",
}

func previewValue(out *strings.Builder, value any, indent string) {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 0 {
			out.WriteString(indent + "未附带\n")
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			label := previewFields[k]
			if label == "" {
				label = k
			}
			out.WriteString(indent + label + "　")
			switch sub := v[k].(type) {
			case []any:
				if len(sub) == 0 {
					out.WriteString("无\n")
					continue
				}
				if _, ok := sub[0].(map[string]any); !ok {
					sep := " / "
					if k == "driver_umd" {
						sep = "."
					}
					for i, n := range sub {
						if i > 0 {
							out.WriteString(sep)
						}
						fmt.Fprint(out, n)
					}
					out.WriteString("\n")
					continue
				}
				out.WriteString("\n")
			case map[string]any:
				out.WriteString("\n")
			}
			previewValue(out, v[k], indent+"　")
		}
	case []any:
		for i, x := range v {
			if i != 0 {
				out.WriteString("\n")
			}
			previewValue(out, x, indent)
		}
	default:
		out.WriteString(previewLabel(fmt.Sprint(v)) + "\n")
	}
}

// These labels describe constrained report values, never exception text.
var previewTerms = map[string]string{
	"operation": "当前操作", "verify_feed": "检查更新来源", "verify_file": "检查更新文件", "swap": "替换程序", "rollback": "恢复旧版本", "range": "继续下载", "persistent": "修复资源", "launch": "启动", "sync": "同步", "fetch": "获取内容", "write": "写入", "init": "初始化", "display": "显示", "complete": "完成", "post_wait": "恢复响应", "availability": "可用性检查", "background": "后台请求",
	"signature_invalid": "无法确认更新来源", "signature": "来源无法确认", "hash_mismatch": "文件校验失败", "replace_failed": "替换失败", "restore_failed": "恢复失败", "bad_range": "无法继续下载", "access_denied": "写入被拒绝", "launch_failed": "启动失败", "patch_failed": "补丁未完成", "identity_mismatch": "账号不匹配", "network": "网络", "disk_full": "空间不足", "startup": "启动", "partial_repair": "部分修复", "recovered": "已恢复", "install_disabled": "不可安装", "patch_blocked": "补丁受阻", "patch_state": "补丁状态", "available_again": "恢复可用", "file_result": "文件处理结果", "waiting": "等待适配", "repeated_pressure": "后台请求异常", "network_summary": "网络摘要",
	"install": "安装", "patch": "补丁", "update": "更新", "download": "下载", "news": "公告", "artwork": "图片", "none": "无", "primary": "主站", "backup": "备用", "both": "主站和备用", "accepted206": "继续下载", "restart200": "重新下载", "complete_part": "已完整", "mixed": "多种", "2_3": "2 至 3", "4_plus": "至少 4", "unavailable": "不可用", "partial": "部分完成", "skipped": "已跳过", "other": "其他", "win11": "Windows 11", "win10": "Windows 10", "game": "游戏", "program": "工具箱", "fixed": "本地磁盘", "d3d11": "Direct3D 11",
}

func previewLabel(value string) string {
	if label, ok := previewTerms[value]; ok {
		return label
	}
	switch value {
	case "manual":
		return "手动导出"
	case "auto":
		// The same wire format is used for confirmed one-time uploads.
		return "脱敏报告"
	case "operation.failure":
		return "操作异常"
	case "panic":
		return "程序崩溃"
	case "ok":
		return "正常"
	case "unknown":
		return "未知"
	case "failed":
		return "失败"
	case "off":
		return "关闭"
	case "once":
		return "1 次"
	case "two_three":
		return "2 至 3 次"
	case "four_plus":
		return "4 次以上"
	case "standalone":
		return "便携版"
	case "installed":
		return "安装版"
	case "game.transfer":
		return "游戏下载与修复"
	case "app.update":
		return "工具箱更新"
	case "network.pressure":
		return "网络异常"
	case "patch.failure", "patch.blocked":
		return "补丁处理"
	case "local":
		return "本机"
	case "replace":
		return "替换文件"
	case "sharing_violation":
		return "文件被占用"
	case "readback":
		return "文件复核"
	case "repair":
		return "修复"
	case "cn":
		return "国服"
	case "bili":
		return "哔哩哔哩服"
	case "jp":
		return "日服"
	case "kr":
		return "韩服"
	case "intl":
		return "国际服"
	case "tw":
		return "繁中服"
	case "lt250ms":
		return "不到 0.25 秒"
	case "b250ms_1s":
		return "0.25 至 1 秒"
	case "b1_5s":
		return "1 至 5 秒"
	case "b5_15s":
		return "5 至 15 秒"
	case "b15_60s":
		return "15 至 60 秒"
	case "ge60s":
		return "至少 60 秒"
	}
	return value
}
