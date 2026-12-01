// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	portable "github.com/stellasora-cafe/ss-cafe-tool"
	"golang.org/x/sys/windows"
)

const (
	shcneCreate      = 0x00000002
	shcneUpdateDir   = 0x00001000
	shcneUpdateItem  = 0x00002000
	shcnfPathW       = 0x0005
	shcnfFlushNoWait = 0x2000
)

var shChangeNotify = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")

func (profile regionProfile) desktopShortcut(directory string) (string, error) {
	desktop, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return "", err
	}
	launcher, err := os.Executable()
	if err != nil {
		return "", err
	}
	dataDir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	defaultDir, err := portable.DefaultDataDir(launcher)
	if err == nil && strings.EqualFold(filepath.Clean(dataDir), defaultDir) {
		dataDir = ""
	}
	path := filepath.Join(desktop, profile.tag+".lnk")
	return path, profile.saveGameShortcut(directory, path, filepath.Clean(launcher), dataDir, notifyShortcutSaved)
}

func (profile regionProfile) saveGameShortcut(directory, path, launcher, dataDir string, notify func(path string, replaced bool)) error {
	icon := filepath.Join(directory, profile.executable)
	if info, err := os.Stat(icon); err != nil || !info.Mode().IsRegular() {
		icon = launcher
	}
	args := "--launch-game --region=" + string(profile.id)
	if dataDir != "" {
		args += " --data-dir " + windows.EscapeArg(dataDir)
	}

	return withShellLink(func(link, persist unsafe.Pointer) error {
		for _, setting := range []struct {
			action string
			method int
			value  string
		}{
			{"设置目标", 20, launcher},
			{"设置工作目录", 9, filepath.Dir(launcher)},
			{"设置启动参数", 11, args},
		} {
			value, err := windows.UTF16PtrFromString(setting.value)
			if err != nil {
				return err
			}
			hr := shortcutCall(link, setting.method, uintptr(unsafe.Pointer(value)))
			runtime.KeepAlive(value)
			if err := shortcutHRESULT(setting.action, hr); err != nil {
				return err
			}
		}
		iconPath, err := windows.UTF16PtrFromString(icon)
		if err != nil {
			return err
		}
		hr := shortcutCall(link, 17, uintptr(unsafe.Pointer(iconPath)), 0) // IShellLinkW::SetIconLocation
		runtime.KeepAlive(iconPath)
		if err := shortcutHRESULT("设置图标", hr); err != nil {
			return err
		}
		return publishShortcut(persist, path, notify)
	})
}

func withShellLink(fn func(link, persist unsafe.Pointer) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, syscall.Errno(1)) {
		return err
	}
	defer windows.CoUninitialize()

	clsid, _ := windows.GUIDFromString("{00021401-0000-0000-C000-000000000046}")
	linkIID, _ := windows.GUIDFromString("{000214F9-0000-0000-C000-000000000046}")
	persistIID, _ := windows.GUIDFromString("{0000010B-0000-0000-C000-000000000046}")

	var link unsafe.Pointer
	create := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1,
		uintptr(unsafe.Pointer(&linkIID)), uintptr(unsafe.Pointer(&link)))
	if err := shortcutHRESULT("创建 IShellLink", hr); err != nil {
		return err
	}
	defer shortcutCall(link, 2) // IUnknown::Release

	var persist unsafe.Pointer
	hr = shortcutCall(link, 0, uintptr(unsafe.Pointer(&persistIID)), uintptr(unsafe.Pointer(&persist)))
	runtime.KeepAlive(&persistIID)
	if err := shortcutHRESULT("获取 IPersistFile", hr); err != nil {
		return err
	}
	defer shortcutCall(persist, 2)
	return fn(link, persist)
}

func publishShortcut(persist unsafe.Pointer, path string, notify func(path string, replaced bool)) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".stella-shortcut-*.lnk")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err := temp.Close(); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(temp.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	hr := shortcutCall(persist, 6, uintptr(unsafe.Pointer(from)), 0)
	if err := shortcutHRESULT("保存快捷方式", hr); err != nil {
		return err
	}
	_, err = os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	replaced := err == nil
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING); err != nil {
		return err
	}
	notify(path, replaced)
	return nil
}

func notifyShortcutSaved(path string, replaced bool) {
	item, _ := windows.UTF16PtrFromString(path)
	desktop, _ := windows.UTF16PtrFromString(filepath.Dir(path))
	event := uintptr(shcneCreate)
	if replaced {
		event = shcneUpdateItem
	}
	shChangeNotify.Call(event, shcnfPathW, uintptr(unsafe.Pointer(item)), 0)
	shChangeNotify.Call(shcneUpdateDir, shcnfPathW|shcnfFlushNoWait, uintptr(unsafe.Pointer(desktop)), 0)
}

//go:uintptrescapes
func shortcutCall(object unsafe.Pointer, method int, args ...uintptr) uintptr {
	vtable := *(*unsafe.Pointer)(object)
	entry := *(*uintptr)(unsafe.Add(vtable, uintptr(method)*unsafe.Sizeof(uintptr(0))))
	hr, _, _ := syscall.SyscallN(entry, append([]uintptr{uintptr(object)}, args...)...)
	return hr
}

func shortcutHRESULT(action string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s失败（0x%08x）", action, uint32(hr))
	}
	return nil
}
