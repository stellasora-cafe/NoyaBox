package diagnostics

import (
	"errors"
	"golang.org/x/sys/windows"
	"unsafe"
)

// DPAPI binds the token to this Windows user. No plaintext fallback.
func protect(input []byte, encrypt bool) ([]byte, error) {
	if len(input) == 0 || len(input) > maxStateBytes {
		return nil, errors.New("文件无效")
	}
	src := windows.DataBlob{Size: uint32(len(input)), Data: &input[0]}
	var dst windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptUnprotectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, errors.New("无法使用当前 Windows 账户保存或读取诊断队列")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	value := unsafe.Slice(dst.Data, int(dst.Size))
	defer clear(value)
	return append([]byte(nil), value...), nil
}
