package noyabox

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func dataReparsePoint(info fs.FileInfo) bool {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func checkDataFile(f *os.File) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return &os.PathError{Op: "migrate", Path: f.Name(), Err: fs.ErrInvalid}
	}
	return nil
}

// Open relative to the pinned parent without following any reparse point.
// Deny writers and renames from the final hash check through deletion. Mark
// that same handle for deletion so a replacement at this path is never lost.
func removeMigrationEntry(ctx context.Context, parent *os.Root, e migrationEntry) error {
	base, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer base.Close()
	name := filepath.Join(LegacyDataDirName, e.name)
	path, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(base.Fd()),
		ObjectName:    path,
		Attributes:    windows.OBJ_DONT_REPARSE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var h windows.Handle
	err = windows.NtCreateFile(&h, windows.FILE_GENERIC_READ|windows.DELETE, &attrs,
		&windows.IO_STATUS_BLOCK{}, nil, 0, windows.FILE_SHARE_READ, windows.FILE_OPEN,
		windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), name)
	defer f.Close()
	if e.info.IsDir() {
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if dataReparsePoint(info) || !os.SameFile(info, e.info) {
			return fs.ErrInvalid
		}
	} else if err := e.verify(ctx, f); err != nil {
		return err
	}
	del := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &del, 1)
}

// MoveFile fails if another process created the target during the copy.
func publishDataDir(stage, current string) error {
	from, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(current)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}
