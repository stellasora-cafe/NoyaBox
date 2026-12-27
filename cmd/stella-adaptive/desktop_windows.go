package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func readLock(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("无法锁定 %s，请完整解压补丁并关闭游戏及启动器。%w", filepath.Base(path), err)
	}
	return os.NewFile(uintptr(h), path), nil
}

func unique(key string) (func(), error) {
	name, err := windows.UTF16PtrFromString("Local\\StellaCafeAdaptive-" + key)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if h != 0 && h != windows.InvalidHandle {
			windows.CloseHandle(h)
		}
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, errors.New("该游戏目录已有安装任务正在运行")
		}
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

func checkSpace(dir string, need uint64) error {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	var free uint64
	if err = windows.GetDiskFreeSpaceEx(path, &free, nil, nil); err != nil {
		return err
	}
	if free < need {
		return fmt.Errorf("%s 空间不足，至少需要 %.1f GB 可用空间", filepath.VolumeName(dir), float64(need)/1e9)
	}
	return nil
}

// OPENFILENAMEW. The common dialog only returns a path. Nothing selected in it
// is passed to ShellExecute or used as an executable.
type openFileName struct {
	Size                         uint32
	Owner, Instance              uintptr
	Filter, CustomFilter         *uint16
	MaxCustomFilter, FilterIndex uint32
	File                         *uint16
	MaxFile                      uint32
	FileTitle                    *uint16
	MaxFileTitle                 uint32
	InitialDir, Title            *uint16
	Flags                        uint32
	FileOffset, FileExtension    uint16
	DefExt                       *uint16
	CustomData, Hook             uintptr
	Template                     *uint16
	Reserved                     uintptr
	ReservedSize, FlagsEx        uint32
}

func pickGame(exe string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dlg := windows.NewLazySystemDLL("comdlg32.dll")
	title, _ := windows.UTF16PtrFromString("请选择游戏目录中的 " + exe + "（仅定位，不会启动）")
	filter := utf16.Encode([]rune("游戏主程序 (" + exe + ")\x00" + exe + "\x00\x00"))
	buf := make([]uint16, 32768)
	req := openFileName{Title: title, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)),
		Flags: 0x00080000 | 0x00001000 | 0x00000800 | 0x00000008 | 0x00000004 | 0x02000000}
	req.Size = uint32(unsafe.Sizeof(req))
	ok, _, _ := dlg.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&req)))
	runtime.KeepAlive(&req)
	if ok == 0 {
		code, _, _ := dlg.NewProc("CommDlgExtendedError").Call()
		if code != 0 {
			return "", fmt.Errorf("打开选择窗口失败 (0x%X)，可改为粘贴目录路径", code)
		}
		return "", nil
	}
	filename := windows.UTF16ToString(buf)
	if !strings.EqualFold(filepath.Base(filename), exe) {
		return "", fmt.Errorf("请选择 %s", exe)
	}
	return filepath.Dir(filename), nil
}
