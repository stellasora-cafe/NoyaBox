// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Keep scalar payloads verbatim, including their string terminators.
type vdfField struct {
	kind     byte
	key      string
	raw      []byte
	children []vdfField
}

func parseVDF(b *bytes.Buffer, depth int) ([]vdfField, error) {
	if depth > 64 {
		return nil, errors.New("Steam 快捷方式嵌套过深")
	}
	var fields []vdfField
	for {
		k, err := b.ReadByte()
		if err != nil {
			return nil, err
		}
		if k == 8 {
			return fields, nil
		}
		key, err := b.ReadString(0)
		if err != nil {
			return nil, err
		}
		f := vdfField{kind: k, key: key[:len(key)-1]}
		switch k {
		case 0:
			f.children, err = parseVDF(b, depth+1)
		case 1:
			f.raw, err = b.ReadBytes(0)
		default:
			n := 0
			switch k {
			case 2, 3, 4, 6:
				n = 4
			case 7, 10:
				n = 8
			case 5:
				data := b.Bytes()
				for {
					if len(data)-n < 2 {
						return nil, io.ErrUnexpectedEOF
					}
					n += 2
					if data[n-2] == 0 && data[n-1] == 0 {
						break
					}
				}
			default:
				return nil, fmt.Errorf("未知 Steam VDF 类型 %d", k)
			}
			if b.Len() < n {
				return nil, io.ErrUnexpectedEOF
			}
			f.raw = b.Next(n)
		}
		if err != nil {
			return nil, err
		}
		fields = append(fields, f)
	}
}

func writeVDF(b *bytes.Buffer, fields []vdfField) {
	for _, f := range fields {
		b.WriteByte(f.kind)
		b.WriteString(f.key)
		b.WriteByte(0)
		if f.kind == 0 {
			writeVDF(b, f.children)
		} else {
			b.Write(f.raw)
		}
	}
	b.WriteByte(8)
}

func shortcutAppID(exe, name string) uint32 {
	return crc32.ChecksumIEEE([]byte(exe+name)) | 0x80000000
}

func shortcutGameID(appID uint32) uint64 {
	return uint64(appID)<<32 | 0x02000000
}

func steamTitle(p regionProfile) string {
	if p.id == regionCN {
		return "星塔旅人"
	}
	return "星塔旅人 · " + p.label
}

func shortcutData(old []byte, profile regionProfile, dir, args string) ([]byte, uint32, uint64, error) {
	root := []vdfField{{key: "shortcuts"}}
	if old != nil {
		b := bytes.NewBuffer(old)
		var err error
		root, err = parseVDF(b, 0)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("读取 Steam 快捷方式失败：%w", err)
		}
		if b.Len() != 0 || len(root) != 1 || root[0].kind != 0 || !strings.EqualFold(root[0].key, "shortcuts") {
			return nil, 0, 0, errors.New("Steam 快捷方式文件结构无效")
		}
	}
	gamePath := filepath.Join(dir, profile.executable)
	path, err := os.Executable()
	if err != nil {
		return nil, 0, 0, err
	}
	launch := "--launch-game"
	if profile.id.supportsPatch() {
		launch = "--launch-protected"
	}
	args = strings.TrimSpace(fmt.Sprintf("--region %s %s --from-steam %s", profile.id, launch, args))
	exe := "\"" + path + "\""
	name := steamTitle(profile)
	var entry *vdfField
	used := map[string]bool{}
	for i := range root[0].children {
		e := &root[0].children[i]
		used[e.key] = true
		var storedExe, storedStartDir, storedIcon, storedLaunch string
		for _, f := range e.children {
			if f.kind != 1 {
				continue
			}
			value := string(bytes.TrimSuffix(f.raw, []byte{0}))
			switch {
			case strings.EqualFold(f.key, "Exe"):
				storedExe = filepath.Clean(strings.Trim(value, "\""))
			case strings.EqualFold(f.key, "StartDir"):
				storedStartDir = filepath.Clean(strings.Trim(value, "\""))
			case strings.EqualFold(f.key, "icon"):
				storedIcon = filepath.Clean(strings.Trim(value, "\""))
			case strings.EqualFold(f.key, "LaunchOptions"):
				storedLaunch = value
			}
		}
		samePath := func(a, b string) bool {
			if a == "" || b == "" {
				return false
			}
			return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
		}
		// A different server may now occupy the same installation directory.
		// Preserve its Steam ID and artwork, even for a shared executable name.
		if fields := strings.Fields(storedLaunch); len(fields) >= 2 && fields[0] == "--region" && fields[1] != string(profile.id) {
			continue
		}
		match := samePath(storedExe, gamePath)
		if !match && samePath(storedStartDir, filepath.Clean(dir)) {
			// Match an existing toolbox-managed shortcut even if the launcher
			// executable was renamed or moved.
			if samePath(storedExe, path) ||
				samePath(storedIcon, gamePath) ||
				strings.Contains(storedLaunch, "--from-steam") {
				match = true
			}
		}
		if match {
			entry = e
			break
		}
	}
	creating := entry == nil
	if creating {
		i := 0
		for used[strconv.Itoa(i)] {
			i++
		}
		root[0].children = append(root[0].children, vdfField{key: strconv.Itoa(i)})
		entry = &root[0].children[len(root[0].children)-1]
	}
	var id uint32
	for _, f := range entry.children {
		if f.kind == 2 && strings.EqualFold(f.key, "appid") {
			id = binary.LittleEndian.Uint32(f.raw)
			break
		}
	}
	if id == 0 {
		id = shortcutAppID(exe, name)
	}
	set := func(f vdfField, update bool) {
		for i := range entry.children {
			if strings.EqualFold(f.key, entry.children[i].key) {
				if update {
					f.key = entry.children[i].key
					entry.children[i] = f
				}
				return
			}
		}
		if creating || update {
			entry.children = append(entry.children, f)
		}
	}
	integer := func(key string, n uint32, update bool) {
		set(vdfField{kind: 2, key: key, raw: binary.LittleEndian.AppendUint32(nil, n)}, update)
	}
	str := func(key, s string, update bool) { set(vdfField{kind: 1, key: key, raw: append([]byte(s), 0)}, update) }
	integer("appid", id, true)
	str("AppName", name, true)
	str("Exe", exe, true)
	str("StartDir", "\""+dir+"\"", true)
	str("icon", gamePath, true)
	str("LaunchOptions", args, true)
	for _, k := range []string{"ShortcutPath", "DevkitGameID", "FlatpakAppID", "sortas"} {
		str(k, "", false)
	}
	for _, k := range []string{"IsHidden", "OpenVR", "Devkit", "DevkitOverrideAppID", "LastPlayTime"} {
		integer(k, 0, false)
	}
	integer("AllowDesktopConfig", 1, false)
	integer("AllowOverlay", 1, false)
	set(vdfField{key: "tags"}, false)
	var b bytes.Buffer
	writeVDF(&b, root)
	return b.Bytes(), id, shortcutGameID(id), nil
}

func steamAtomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".steam-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
