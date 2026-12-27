//go:build windows

package tracker

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unsafe"
)

func gameExecutable(name string) bool {
	return strings.EqualFold(name, "xtlr.exe") || strings.EqualFold(name, "StellaSora.exe")
}

func gameImagePath(handle windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:size]), nil
}

func (nativeGameReader) Processes(ctx context.Context) ([]Process, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("CreateToolhelp32Snapshot failed: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	result := []Process{}
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := windows.UTF16ToString(entry.ExeFile[:])
		if !gameExecutable(name) {
			continue
		}
		var path string
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err == nil {
			path, _ = gameImagePath(h)
			windows.CloseHandle(h)
		}
		result = append(result, Process{Name: name, PID: int(entry.ProcessID), Path: path})
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("进程列表读取不完整，已停止选择客户端，请重试: %w", err)
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := strings.ToLower(result[i].Name), strings.ToLower(result[j].Name)
		if a == b {
			return result[i].PID < result[j].PID
		}
		return a < b
	})
	return result, nil
}

// A zero PID selects the only running game instance.
func (r nativeGameReader) Open(ctx context.Context, pid int) (gameSession, error) {
	if pid < 0 {
		return nil, errors.New("PID 必须是正整数")
	}
	procs, err := r.Processes(ctx)
	if err != nil {
		return nil, err
	}
	if pid == 0 {
		switch len(procs) {
		case 0:
			return nil, errors.New("未找到游戏进程 xtlr.exe / StellaSora.exe，请先登录游戏并进入主界面")
		case 1:
			pid = procs[0].PID
		default:
			return nil, errors.New("检测到多个游戏客户端，请按 PID 选择具体实例，或使用 --pid")
		}
	}
	mismatch := fmt.Errorf("所选游戏进程 PID %d 已退出或不再匹配，请重新选择", pid)
	for _, p := range procs {
		if p.PID != pid {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
		if err != nil {
			return nil, fmt.Errorf("无法只读打开进程 PID %d: %w", pid, err)
		}
		path, err := gameImagePath(h)
		if err != nil || !strings.EqualFold(filepath.Base(path), p.Name) {
			windows.CloseHandle(h)
			return nil, mismatch
		}
		return &nativeGameSession{gameProcessMemory: &windowsGameMemory{handle: h}}, nil
	}
	return nil, mismatch
}

type windowsGameMemory struct {
	mu      sync.RWMutex
	handle  windows.Handle
	regions []memoryRegion
	once    sync.Once
}

func (s *nativeGameSession) verifyCampPath(path string) error {
	actual, err := gameImagePath(s.gameProcessMemory.(*windowsGameMemory).handle)
	if err != nil || !sameCampPath(actual, path) {
		return errors.New("游戏路径已变化，等待重新识别区服")
	}
	return nil
}

func (m *windowsGameMemory) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(m.handle)
	m.handle = 0
	return err
}

func (m *windowsGameMemory) CreationTime() (uint64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.handle == 0 {
		return 0, errors.New("游戏进程句柄已关闭")
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(m.handle, &creation, &exit, &kernel, &user); err != nil {
		return 0, fmt.Errorf("无法确认游戏进程启动时间，已停止读取，请重新启动游戏后重试: %w", err)
	}
	return uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime), nil
}

func (m *windowsGameMemory) Regions() []memoryRegion {
	m.once.Do(func() {
		m.mu.RLock()
		defer m.mu.RUnlock()
		var info windows.MemoryBasicInformation
		for addr := uintptr(0); uint64(addr) < 1<<47-1; {
			if windows.VirtualQueryEx(m.handle, addr, &info, unsafe.Sizeof(info)) != nil {
				break
			}
			if info.State == windows.MEM_COMMIT && info.Protect&windows.PAGE_GUARD == 0 {
				switch info.Protect & 255 {
				case windows.PAGE_READONLY, windows.PAGE_READWRITE, windows.PAGE_WRITECOPY, windows.PAGE_EXECUTE_READ, windows.PAGE_EXECUTE_READWRITE, windows.PAGE_EXECUTE_WRITECOPY:
					m.regions = append(m.regions, memoryRegion{uint64(info.BaseAddress), uint64(info.RegionSize), info.Protect, info.Type})
				}
			}
			next := info.BaseAddress + max(info.RegionSize, 0x1000)
			if next <= addr {
				break
			}
			addr = next
		}
	})
	return m.regions
}

func (m *windowsGameMemory) Read(addr uint64, dst []byte) error {
	if len(dst) > 128<<20 {
		return fmt.Errorf("invalid read size: %d", len(dst))
	}
	if len(dst) == 0 {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var count uintptr
	err := windows.ReadProcessMemory(m.handle, uintptr(addr), &dst[0], uintptr(len(dst)), &count)
	if err != nil {
		return fmt.Errorf("ReadProcessMemory failed at 0x%x: %w", addr, err)
	}
	if count != uintptr(len(dst)) {
		return fmt.Errorf("ReadProcessMemory failed at 0x%x", addr)
	}
	return nil
}
