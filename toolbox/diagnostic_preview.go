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
	sections := map[string]string{"manifest.json": "报告", "fault.json": "故障摘要", "system.json": "系统与硬件", "launcher.json": "工具箱设置", "timeline.json": "处理过程", "identity.json": "本次附带的身份"}
	var out strings.Builder
	// Show any attached identity first so it is visible before saving.
	for _, identity := range []bool{true, false} {
		for _, doc := range bundle {
			if (doc.Name == "identity.json") != identity {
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

func previewLabel(value string) string {
	switch value {
	case "manual":
		return "手动导出"
	case "auto":
		return "自动报告"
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
