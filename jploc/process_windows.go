package jploc

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

func isReparsePoint(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	attrs, err := windows.GetFileAttributes(name)
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, err
}
func checkStopped(dir string) error { return checkStoppedFor(dir, "StellaSora.exe") }
func checkStoppedFor(dir, executable string) error {
	err := checkStoppedSnapshot(dir, executable)
	// A same-named client in another installation can exit between the
	// snapshot and the image query. Recheck once after Windows has finished
	// closing the process. Persistent access errors still prevent writes.
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		time.Sleep(25 * time.Millisecond)
		return checkStoppedSnapshot(dir, executable)
	}
	return err
}
func checkStoppedSnapshot(dir, executable string) error {
	snap, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for e = windows.Process32First(snap, &p); e == nil; e = windows.Process32Next(snap, &p) {
		if !strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), executable) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.ProcessID)
		if err != nil {
			return fmt.Errorf("无法检查游戏进程 %d: %w", p.ProcessID, err)
		}
		buf := make([]uint16, 32768)
		n := uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
		windows.CloseHandle(h)
		if err != nil {
			return err
		}
		if strings.EqualFold(filepath.Clean(windows.UTF16ToString(buf[:n])), filepath.Join(dir, executable)) {
			return errors.New("请先关闭当前目录的星塔旅人")
		}
	}
	if errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return nil
	}
	return e
}
