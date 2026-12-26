// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32FreeConsole   = windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole")
	shell32ShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
)

const seeMaskNoCloseProcess = 0x00000040

type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           windows.HWND
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       windows.Handle
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      windows.Handle
	dwHotKey       uint32
	hIconOrMonitor windows.Handle
	hProcess       windows.Handle
}

// DetachConsole detaches any Windows console attached to a CUI build (e.g. when
// launched from Steam via a `go run` binary without -H=windowsgui). It is a
// safe no-op for GUI subsystem builds.
func DetachConsole() {
	_, _, _ = kernel32FreeConsole.Call()
}

// LaunchedBySteam reports whether the current toolbox process is running under
// Steam (carrying Steam overlay environment or GameOverlayRenderer64.dll).
func LaunchedBySteam() bool {
	if os.Getenv("SteamOverlayGameId") != "" || os.Getenv("SteamGameId") != "" || os.Getenv("SteamAppId") != "" {
		return true
	}
	for _, dll := range []string{"GameOverlayRenderer64.dll", "GameOverlayRenderer.dll"} {
		name, err := windows.UTF16PtrFromString(dll)
		if err != nil {
			continue
		}
		var handle windows.Handle
		if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, name, &handle); err == nil && handle != 0 {
			return true
		}
	}
	return false
}

// WaitForPIDExit waits until the given Windows process exits or timeout elapses.
func WaitForPIDExit(pid int, timeout time.Duration) bool {
	if pid <= 0 {
		return true
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(handle)
	ms := uint32(timeout / time.Millisecond)
	if ms == 0 {
		ms = 1
	}
	state, err := windows.WaitForSingleObject(handle, ms)
	return err == nil && state == windows.WAIT_OBJECT_0
}

func (profile regionProfile) detectInstallations() []string {
	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var candidates []string
	for i := range 26 {
		if drives&(1<<i) == 0 {
			continue
		}
		volume := string(rune('A'+i)) + ":\\"
		ptr, _ := windows.UTF16PtrFromString(volume)
		if windows.GetDriveType(ptr) != windows.DRIVE_FIXED {
			continue
		}
		directory := filepath.Join(volume, "YostarGames", profile.tag)
		if root, err := os.OpenRoot(directory); err == nil {
			_, err := profile.localManifest(root)
			root.Close()
			if err == nil {
				candidates = append(candidates, directory)
			}
		}
	}
	if len(candidates) == 0 && profile.id == regionJP {
		if directory := profile.officialInstallPath(); directory != "" {
			candidates = append(candidates, directory)
		}
	}
	return candidates
}

func (profile regionProfile) clearGameSettings() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, profile.registry, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	names, err := key.ReadValueNames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := key.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (profile regionProfile) gameRunning(directory string) bool {
	return profile.matchGameProcess(directory, true)
}

// A launch or file operation must be conservative on access errors. The
// dashboard, however, only reports a running client for a confirmed match.
func (profile regionProfile) matchGameProcess(directory string, assumeOnError bool) bool {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), profile.executable) {
			process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
			if err != nil {
				if assumeOnError {
					return true
				}
				continue
			}
			buffer := make([]uint16, 32768)
			size := uint32(len(buffer))
			err = windows.QueryFullProcessImageName(process, 0, &buffer[0], &size)
			windows.CloseHandle(process)
			if err != nil {
				if assumeOnError {
					return true
				}
				continue
			}
			running, err := os.Stat(windows.UTF16ToString(buffer[:size]))
			selected, selectedErr := os.Stat(filepath.Join(directory, profile.executable))
			if err != nil || selectedErr != nil {
				if assumeOnError {
					return true
				}
				continue
			}
			if os.SameFile(running, selected) {
				return true
			}
		}
	}
	return false
}

// launchGame starts the game as a direct child process via CreateProcessW so
// Steam's GameOverlayRenderer64.dll hook and overlay environment propagate into
// the game (enabling Shift+Tab and playtime tracking). It falls back to
// ShellExecute only if Windows reports elevation is required.
func (profile regionProfile) launchGame(ctx context.Context, directory string, params []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	exePath := filepath.Join(directory, profile.executable)
	cmd := exec.Command(exePath, params...)
	cmd.Dir = directory
	if err := cmd.Start(); err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) && errno == 740 {
			return shellExecuteGame(ctx, exePath, directory, params)
		}
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// launchGameAndWait spawns the game as a direct child process and blocks until
// the game exits so Steam tracks playtime, Steam Input, and Shift+Tab overlay
// across the full session without opening a toolbox window.
func (profile regionProfile) launchGameAndWait(ctx context.Context, directory string, params []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	exePath := filepath.Join(directory, profile.executable)
	cmd := exec.Command(exePath, params...)
	cmd.Dir = directory
	if err := cmd.Start(); err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) && errno == 740 {
			return shellExecuteGameAndWait(ctx, exePath, directory, params)
		}
		return false, err
	}
	_ = cmd.Wait()
	return true, nil
}

// shellExecuteGameAndWait handles UAC-elevated game executables directly on the
// calling OS thread without touching mygo's GUI event loop.
func shellExecuteGameAndWait(ctx context.Context, exePath, directory string, params []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	file, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return false, err
	}
	cwd, err := windows.UTF16PtrFromString(directory)
	if err != nil {
		return false, err
	}
	escaped := make([]string, len(params))
	for i, arg := range params {
		escaped[i] = windows.EscapeArg(arg)
	}
	args, err := windows.UTF16PtrFromString(strings.Join(escaped, " "))
	if err != nil {
		return false, err
	}
	info := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        seeMaskNoCloseProcess,
		lpFile:       file,
		lpParameters: args,
		lpDirectory:  cwd,
		nShow:        windows.SW_SHOWNORMAL,
	}
	r1, _, callErr := shell32ShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(file)
	runtime.KeepAlive(args)
	runtime.KeepAlive(cwd)
	if r1 == 0 {
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return true, nil
		}
		return false, callErr
	}
	if info.hProcess != 0 {
		defer windows.CloseHandle(info.hProcess)
		_, _ = windows.WaitForSingleObject(info.hProcess, windows.INFINITE)
	}
	return true, nil
}

func shellExecuteGame(ctx context.Context, exePath, directory string, params []string) error {
	file, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	cwd, err := windows.UTF16PtrFromString(directory)
	if err != nil {
		return err
	}
	escaped := make([]string, len(params))
	for i, arg := range params {
		escaped[i] = windows.EscapeArg(arg)
	}
	args, err := windows.UTF16PtrFromString(strings.Join(escaped, " "))
	if err != nil {
		return err
	}
	var launchErr error
	mygo.RunOnMain(func() {
		launchErr = ctx.Err()
		if launchErr == nil {
			launchErr = windows.ShellExecute(0, nil, file, args, cwd, windows.SW_SHOWNORMAL)
		}
	})
	if errors.Is(launchErr, windows.ERROR_CANCELLED) {
		return context.Canceled
	}
	return launchErr
}

// Chromium stores the JSON downloadPath setting as a length-prefixed
// DOMString. Read available records without opening or locking its database.
func (profile regionProfile) officialInstallPath() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	entries, _ := filepath.Glob(filepath.Join(base, profile.tag+"_Gamelauncher", "Local Storage", "leveldb", "*"))
	slices.Reverse(entries)
	for _, entry := range entries {
		if ext := filepath.Ext(entry); ext != ".log" && ext != ".ldb" {
			continue
		}
		info, err := os.Stat(entry)
		if err != nil || info.Size() > 16<<20 {
			continue
		}
		data, err := os.ReadFile(entry)
		if err != nil {
			continue
		}
		key := []byte("_file://\x00\x01downloadPath")
		for {
			i := bytes.LastIndex(data, key)
			if i < 0 {
				break
			}
			value := data[i+len(key):]
			data = data[:i]
			length, n := binary.Uvarint(value)
			if n <= 0 || length < 2 || length > uint64(len(value)-n) {
				continue
			}
			value = value[n : n+int(length)]
			var encoded string
			switch value[0] {
			case 1:
				var text strings.Builder
				for _, c := range value[1:] {
					text.WriteRune(rune(c))
				}
				encoded = text.String()
			case 0:
				units := make([]uint16, (len(value)-1)/2)
				for k := range units {
					units[k] = binary.LittleEndian.Uint16(value[1+2*k:])
				}
				encoded = string(utf16.Decode(units))
			default:
				continue
			}
			var directory string
			if json.Unmarshal([]byte(encoded), &directory) != nil || !filepath.IsAbs(directory) {
				continue
			}
			root, err := os.OpenRoot(directory)
			if err != nil {
				continue
			}
			_, err = profile.localManifest(root)
			root.Close()
			if err == nil {
				return directory
			}
		}
	}
	return ""
}
