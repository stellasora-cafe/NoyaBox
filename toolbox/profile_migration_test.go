// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

func TestProfileMigration(t *testing.T) {
	for _, choice := range []string{"退出工具箱", "使用全新档案", "迁移档案", "重试", "清理失败"} {
		t.Run(choice, func(t *testing.T) {
			p := dashboardPanel(t)
			p.animateUI = true
			base := t.TempDir()
			p.dataDirectory = filepath.Join(base, noyabox.ID)
			source := filepath.Join(base, noyabox.LegacyDataDirName)
			if err := os.Mkdir(source, 0700); err != nil {
				t.Fatal(err)
			}
			appearance := filepath.Join(source, appearanceFile)
			if err := os.WriteFile(appearance, []byte("{\"dark\":true}"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := toolboxAgreement.accept(source); err != nil {
				t.Fatal(err)
			}
			quits, completed, starts := 0, 0, 0
			m := &ProfileMigration{Source: source, OnComplete: func() { completed++ }}
			quit := func() { quits++ }
			v := ui.NewTester(func() {
				p.launcherMigration(m, quit, func() {
					p.launcherConsent(false, func() { starts++ }, quit, p.view)
				})
			}, launcherMinWidth, launcherMinHeight)
			v.Advance(time.Second)
			if !v.HasText("是否从星塔工具箱迁移？") || v.HasText("同意并继续") || p.signals != nil {
				t.Fatal("wrong startup step", v.Texts())
			}
			waitFor := func(label string) {
				t.Helper()
				until := time.Now().Add(5 * time.Second)
				for !v.HasText(label) && time.Now().Before(until) {
					time.Sleep(time.Millisecond)
					v.Frame()
				}
				v.Advance(time.Second)
				if !v.HasText(label) {
					t.Fatal(label, v.Texts())
				}
			}
			if choice == "重试" {
				missing := filepath.Join(base, "moved")
				if err := os.Rename(source, missing); err != nil {
					t.Fatal(err)
				}
				clickDashboard(t, v, "迁移档案")
				waitFor("找不到旧档案，请检查原目录或使用全新档案。")
				if completed != 0 {
					t.Fatal("failed copy advanced onboarding")
				}
				if err := os.Rename(missing, source); err != nil {
					t.Fatal(err)
				}
				choice = "迁移档案"
			}
			if choice == "清理失败" {
				if runtime.GOOS != "windows" {
					t.Skip("uses Windows file sharing")
				}
				locked, err := os.Open(appearance)
				if err != nil {
					t.Fatal(err)
				}
				defer locked.Close()
				clickDashboard(t, v, "迁移档案")
				waitFor("档案已迁移")
				if !v.HasText(source) || v.HasText("使用全新档案") || !readAppearance(source).Dark {
					t.Fatal("must identify leftover files without offering to migrate twice", v.Texts())
				}
				clickDashboard(t, v, "继续")
			} else {
				clickDashboard(t, v, choice)
			}
			if choice == "退出工具箱" {
				if src, err := noyabox.LegacyDataDir(p.dataDirectory); err != nil || src != source || quits != 1 || completed != 0 {
					t.Fatal("exit counted as a choice", src, err, quits, completed)
				}
				checkBindings(t, v)
				return
			}
			waitFor("欢迎使用尘沙工具箱")
			if completed != 1 || quits != 0 || starts != 0 || HasToolboxConsent(p.dataDirectory) || v.HasText("迁移档案") {
				t.Fatal("unexpected consent or migration state", v.Texts())
			}
			if next, err := noyabox.LegacyDataDir(p.dataDirectory); err != nil || next != "" {
				t.Fatal("must not ask on next launch", next, err)
			}
			if choice == "迁移档案" {
				if _, err := os.Lstat(source); !os.IsNotExist(err) || !p.appearance.Dark {
					t.Fatal("migration did not switch profiles and clean up", err)
				}
			} else if choice == "清理失败" {
				if !p.appearance.Dark {
					t.Fatal("incomplete cleanup must still select the migrated profile")
				}
			} else if !readAppearance(source).Dark || !HasToolboxConsent(source) || p.appearance.Dark {
				t.Fatal("fresh profile must leave original files in place")
			}
			clickDashboard(t, v, "同意并继续")
			if starts != 1 || p.signals == nil {
				t.Fatal("launcher not mounted exactly once")
			}
			checkBindings(t, v)
		})
	}
}
