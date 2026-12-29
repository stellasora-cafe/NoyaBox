// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func steamInstall() (string, error) {
	for _, r := range []struct {
		root  registry.Key
		key   string
		names []string
	}{
		{registry.CURRENT_USER, `Software\Valve\Steam`, []string{"SteamPath", "SteamExe"}},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Valve\Steam`, []string{"InstallPath"}},
		{registry.LOCAL_MACHINE, `SOFTWARE\Valve\Steam`, []string{"InstallPath"}},
	} {
		key, err := registry.OpenKey(r.root, r.key, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		for _, name := range r.names {
			v, _, err := key.GetStringValue(name)
			if err != nil || !filepath.IsAbs(v) {
				continue
			}
			if name == "SteamExe" {
				v = filepath.Dir(v)
			}
			if st, err := os.Stat(filepath.Join(v, "steam.exe")); err == nil && st.Mode().IsRegular() {
				key.Close()
				return filepath.Clean(v), nil
			}
		}
		key.Close()
	}
	return "", errors.New("未找到 Steam，请先安装并登录 Steam")
}

func steamActiveProcess() (pid, user uint32) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam\ActiveProcess`, registry.QUERY_VALUE)
	if err != nil {
		return 0, 0
	}
	defer key.Close()
	value, kind, err := key.GetIntegerValue("PID")
	if err != nil || kind != registry.DWORD || value == 0 {
		return 0, 0
	}
	pid = uint32(value)
	value, kind, err = key.GetIntegerValue("ActiveUser")
	if err == nil && kind == registry.DWORD {
		user = uint32(value)
	}
	return pid, user
}

func steamRunningPID(activePID uint32) (uint32, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	var pid uint32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "steam.exe") {
			if activePID == 0 || e.ProcessID == activePID {
				return e.ProcessID, nil
			}
			if pid == 0 {
				pid = e.ProcessID
			}
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return pid, nil
	}
	return 0, err
}

func startSteam(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

const steamExitTimeout = 20 * time.Second

func waitForSteamExit(ctx context.Context, exited func() (bool, error), retryPollErrors bool) error {
	ctx, cancel := context.WithTimeout(ctx, steamExitTimeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var pollErr error
	for {
		if err := ctx.Err(); err != nil {
			return errors.Join(err, pollErr)
		}
		var stopped bool
		stopped, pollErr = exited()
		if stopped || (pollErr != nil && !retryPollErrors) {
			return pollErr
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), pollErr)
		case <-ticker.C:
		}
	}
}

func (p regionProfile) steamAction(ctx context.Context, dataDir, dir string, params []string, register bool, status func(string, int, int)) (string, error) {
	status("正在查找 Steam 账号", 0, 1)
	root, err := steamInstall()
	if err != nil {
		return "", err
	}
	activePID, activeUser := steamActiveProcess()
	pid, err := steamRunningPID(activePID)
	if err != nil {
		return "", err
	}
	var steamExited func() (bool, error)
	if pid != 0 {
		process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
		if err == nil {
			defer windows.CloseHandle(process)
			steamExited = func() (bool, error) {
				state, err := windows.WaitForSingleObject(process, 0)
				return state == windows.WAIT_OBJECT_0, err
			}
			stopped, err := steamExited()
			if err != nil {
				return "", err
			}
			if stopped {
				steamExited = nil
			}
		} else if !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return "", err
		}
	}
	if steamExited == nil || pid != activePID {
		activeUser = 0
	}
	return p.runSteam(ctx, root, dataDir, dir, params, register, status, activeUser, steamExited, startSteam)
}

func (p regionProfile) runSteam(ctx context.Context, root, dataDir, dir string, params []string, register bool, status func(string, int, int), activeUser uint32, steamExited func() (bool, error), invokeSteam func(string, ...string) error) (_ string, resultErr error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	user, err := steamUser(root, activeUser)
	if err != nil {
		return "", fmt.Errorf("读取 Steam 账号失败：%w", err)
	}
	exe := filepath.Join(root, "steam.exe")
	config := filepath.Join(user, "config")
	path := filepath.Join(config, "shortcuts.vdf")
	params = []string{"--data-dir", dataDir}
	escaped := make([]string, len(params))
	for i, s := range params {
		escaped[i] = windows.EscapeArg(s)
	}
	read := func() (old, fresh []byte, id uint32, game uint64, err error) {
		old, err = os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return
		}
		fresh, id, game, err = shortcutData(old, p, dir, strings.Join(escaped, " "))
		return
	}
	old, fresh, id, game, err := read()
	if err != nil {
		return "", err
	}
	changed := !bytes.Equal(old, fresh)
	restart := false
	if changed {
		if steamExited != nil {
			status("正在等待 Steam 退出以更新快捷方式", 0, 1)
			if err := ctx.Err(); err != nil {
				return "", err
			}
			stopped, err := steamExited()
			if err != nil {
				return "", err
			}
			if !stopped {
				if err := invokeSteam(exe, "-shutdown"); err != nil {
					return "", err
				}
				restart = true
				defer func() {
					if !restart {
						return
					}
					var err error
					if !stopped {
						err = waitForSteamExit(context.Background(), steamExited, true)
					}
					if err == nil {
						err = invokeSteam(exe)
					}
					if err != nil {
						resultErr = errors.Join(resultErr, fmt.Errorf("恢复 Steam 客户端失败：%w", err))
					}
				}()
				if err := waitForSteamExit(ctx, steamExited, false); err != nil {
					if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
						return "", errors.New("Steam 未在 20 秒内退出，请手动退出后重试")
					}
					return "", err
				}
				stopped = true
			}
			// Steam can flush play times and other edits while shutting down.
			old, fresh, id, game, err = read()
			if err != nil {
				return "", err
			}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := os.MkdirAll(config, 0755); err != nil {
			return "", err
		}
		if !bytes.Equal(old, fresh) {
			if old != nil {
				if err := steamAtomicWrite(path+".bak", old); err != nil {
					return "", err
				}
			}
			if err := steamAtomicWrite(path, fresh); err != nil {
				return "", err
			}
		}
	}
	status("正在准备 Steam 封面和标题", 0, 1)
	if err := p.steamArtwork(ctx, dataDir, filepath.Join(config, "grid"), id, register); err != nil {
		return "", fmt.Errorf("配置 Steam 封面失败：%w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if register {
		if restart {
			if err := invokeSteam(exe); err != nil {
				return "", err
			}
			restart = false
		}
		return "Steam 快捷方式和封面已更新。", nil
	}
	status("正在通过 Steam 启动游戏", 0, 1)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := invokeSteam(exe, "steam://rungameid/"+strconv.FormatUint(game, 10)); err != nil {
		return "", err
	}
	restart = false
	return "", nil
}

// Leave updates, account selection and game arguments to the Steam client.
func launchSteamApp(uri string) error {
	root, err := steamInstall()
	if err != nil {
		return actionHint("请先安装并登录 Steam。")
	}
	if err := startSteam(filepath.Join(root, "steam.exe"), uri); err != nil {
		return errors.Join(actionHint("请打开 Steam 后重试。"), err)
	}
	return nil
}
