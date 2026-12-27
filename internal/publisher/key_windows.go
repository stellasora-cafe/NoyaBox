// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

// Package publisher handles signing keys and atomic publication to local staging
// directories for Windows maintainer tools. No key handling is linked in the app.
package publisher

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	Toolbox  = "noyabox-ed25519.dpapi"
	Adaptive = "adaptive-ed25519.dpapi"
)

func KeyPath(name string) (string, error) {
	if name != Toolbox && name != Adaptive {
		return "", errors.New("未知的签名用途")
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "StellaSoraCafe", "Publisher", name), nil
}

// Both the key and the release tree are staged beside the final path.
// Unlike os.Rename on Windows, MoveFile refuses to replace an existing file.
func MoveNew(from, to string) error {
	oldPath, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	newPath, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFile(oldPath, newPath)
}

const maxKeyBlob = 64 << 10

func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxKeyBlob {
		return nil, errors.New("发布密钥文件长度无效")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, fmt.Errorf("当前 Windows 用户无法处理发布密钥: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := unsafe.Slice(out.Data, int(out.Size))
	defer clear(buf)
	return append([]byte(nil), buf...), nil
}

func LoadKey(path string) (ed25519.PrivateKey, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	blob, err := io.ReadAll(io.LimitReader(f, maxKeyBlob+1))
	if err != nil {
		return nil, err
	}
	seed, err := dpapi(blob, false)
	if err != nil {
		return nil, err
	}
	defer clear(seed)
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("发布密钥内容无效")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// Repeated invocations print the same public key. Never replace a broken key.
func InitKey(path string) (ed25519.PublicKey, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if err := createKey(path); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	key, err := LoadKey(path)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return key.Public().(ed25519.PublicKey), nil
}

func createKey(path string) error {
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	blob, err := dpapi(seed, true)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".noyabox-*.dpapi")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(blob); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return closeErr
	}
	return MoveNew(tmp.Name(), path)
}
