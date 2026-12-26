// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

type diagnosticEvent struct {
	Time    time.Time `json:"time"`
	Action  string    `json:"action"`
	Outcome string    `json:"outcome"`
}

const historyLimit = 80

func (p *panel) record(action, outcome string) {
	message := []rune(outcome)
	event := diagnosticEvent{time.Now(), p.regionLabel() + " · " + action, string(message[:min(512, len(message))])}
	p.history = append(p.history, event)
	if len(p.history) > historyLimit {
		p.history = p.history[len(p.history)-historyLimit:]
	}
	root, err := os.OpenRoot(filepath.Dir(p.diagnosticsPath))
	if err != nil {
		return
	}
	defer root.Close()
	_ = writeMetadata(root, filepath.Base(p.diagnosticsPath), p.history)
}

func (p *panel) diagnosticText() string {
	localVersion, latest := p.version, p.latest
	if localVersion == "" {
		localVersion = "未识别"
	}
	if latest == "" {
		latest = "未获取"
	}
	var body strings.Builder
	fmt.Fprintf(&body, noyabox.NameZH+" · 本地诊断 · %s\n系统 %s/%s\n本地版本 %s\n悠星最新版本 %s\n启动校验 %s\n下载限速 %s\n",
		p.regionLabel(), runtime.GOOS, runtime.GOARCH, localVersion, latest, checkLabel(p.launchCheck), speedLabel(p.rateLimit))
	if p.pending != "" {
		fmt.Fprintf(&body, "未完成操作 %s\n", p.pending)
	}
	if len(p.history) == 0 {
		body.WriteString("\n暂无操作记录。")
	}
	for i := len(p.history) - 1; i >= 0; i-- {
		event := p.history[i]
		fmt.Fprintf(&body, "\n%s  %s\n%s\n", event.Time.Format("2006-01-02 15:04:05 -0700"), event.Action, event.Outcome)
	}
	return body.String()
}

func (p *panel) exportDiagnostics() {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent: p.window, Title: "导出" + noyabox.NameZH + "诊断",
		DefaultPath: noyabox.NameZH + "诊断.txt",
		Filters:     []mygo.FileFilter{{Name: "文本文件", Extensions: []string{"txt"}}},
	})
	if p.window.IsDestroyed() || (err == nil && path == "") {
		return
	}
	if err == nil {
		err = os.WriteFile(path, []byte(p.diagnosticText()), 0600)
	}
	if err != nil {
		p.status = "导出诊断失败：" + err.Error()
	} else {
		p.status = "诊断已导出。"
	}

	p.publish()
}

func (p *panel) diagnosticsView() {
	t := p.theme(true)

	ui.Themed(t).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24, 30, 24, 30), s.Gap(16), s.Background(t.Background)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Button("返回设置").Key("back").OnClick(func() {
				defer p.publish()
				p.diagnostics = false
				p.settingsOpen = true
			})
			ui.Text("本地诊断").Style(s.FontWeight(s.Bold), s.FontSize(23))
			ui.Box().Style(s.Grow(1), s.Height(36)).DragWindow()
			ui.Button("导出诊断").Key("export").OnClick(p.exportDiagnostics)
			ui.Button("×").Label("关闭诊断").OnClick(func() { defer p.publish(); p.diagnostics = false })
		})
		ui.ScrollView().Key("history").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Text(p.signals.diagnostic).Style(s.Width(s.Fill)).Selectable()
		})

		ui.Show(func() bool { return p.signals.status.Get() != "" }, func() {

			ui.Text(p.signals.status).Style(s.Width(s.Fill), s.TextColor(t.TextMuted))
		})
	})
}
