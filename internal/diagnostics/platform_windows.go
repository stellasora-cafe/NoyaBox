// SPDX-License-Identifier: MIT
package diagnostics

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"math/bits"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var kernel = windows.NewLazySystemDLL("kernel32.dll")
var user = windows.NewLazySystemDLL("user32.dll")

func platform(v object, s Snapshot) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	osver := windows.RtlGetVersion()
	if osver.BuildNumber > 0 && osver.BuildNumber <= 999999 {
		v["build"] = osver.BuildNumber
	}
	if osver.ProductType == 1 && osver.MajorVersion == 10 {
		v["windows"] = "win10"
		if osver.BuildNumber >= 22000 {
			v["windows"] = "win11"
		}
	}
	var proc, native uint16
	if windows.IsWow64Process2(windows.CurrentProcess(), &proc, &native) == nil {
		switch native {
		case 0x8664:
			v["arch"] = "x64"
		case 0x14c:
			v["arch"] = "x86"
		case 0xaa64:
			v["arch"] = "arm64"
		}
	}
	readCPU(v)
	cpu := v["cpu"].(object)
	// RelationProcessorCore records: group count at 30 followed by GROUP_AFFINITY.
	var buf [65536]byte
	n := uint32(len(buf))
	if ok, _, _ := kernel.NewProc("GetLogicalProcessorInformationEx").Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ok != 0 && n <= uint32(len(buf)) && unsafe.Sizeof(uintptr(0)) == 8 {
		cores, threads := 0, 0
		for pos := uint32(0); pos < n; {
			if n-pos < 32 {
				cores = 0
				break
			}
			size := *(*uint32)(unsafe.Pointer(&buf[pos+4]))
			groups := uint32(*(*uint16)(unsafe.Pointer(&buf[pos+30])))
			if size < 32+16*groups || size > n-pos {
				cores = 0
				break
			}
			for g := uint32(0); g < groups; g++ {
				threads += bits.OnesCount64(*(*uint64)(unsafe.Pointer(&buf[pos+32+16*g])))
			}
			cores++
			pos += size
		}
		if cores >= 1 && cores <= 1024 && threads >= cores && threads <= 4096 {
			cpu["cores"] = cores
			cpu["threads"] = threads
		}
	}
	if s.Event.schema() == 4 {
		v["environment"] = environment(s.Directory)
	}
	readRAM(v)
	if vol, ok := v["volume"].(object); ok {
		dir := s.Directory
		if vol["role"] == "program" {
			exe, _ := os.Executable()
			dir = filepath.Dir(exe)
		}
		volume(vol, dir)
	}
	if d, ok := v["display"].(object); ok && s.Window != 0 {
		display(d, s.Window)
	}
	if unsafe.Sizeof(uintptr(0)) == 8 {
		graphics(v, true)
	}
}
func volume(v object, dir string) {
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
		return
	}
	u, e := windows.UTF16PtrFromString(dir)
	if e != nil {
		return
	}
	var path [512]uint16
	if ok, _, _ := kernel.NewProc("GetVolumePathNameW").Call(uintptr(unsafe.Pointer(u)), uintptr(unsafe.Pointer(&path[0])), 512); ok == 0 {
		return
	}
	p := &path[0]
	switch windows.GetDriveType(p) {
	case 2:
		v["drive"] = "removable"
	case 3:
		v["drive"] = "fixed"
	case 4:
		v["drive"] = "remote"
		return
	default:
		return
	}
	var fs [32]uint16
	if windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &fs[0], 32) == nil {
		f := strings.ToLower(windows.UTF16ToString(fs[:]))
		if one(f, "ntfs exfat fat32 refs") {
			v["fs"] = f
		} else {
			v["fs"] = "other"
		}
	}
	var free, total uint64
	if windows.GetDiskFreeSpaceEx(p, &free, &total, nil) == nil {
		v["free_gib"] = []string{"lt1", "b1_5", "b5_20", "b20_100", "ge100"}[bucket(free, 1, 5, 20, 100)]
		v["capacity_gib"] = []string{"lt128", "b128_512", "b512_1024", "ge1024"}[bucket(total, 128, 512, 1024)]
	}
}
func bucket(b uint64, limits ...uint64) int {
	for i, x := range limits {
		if b>>30 < x {
			return i
		}
	}
	return len(limits)
}
func display(d object, hwnd uintptr) {
	proc := user.NewProc("GetDpiForWindow")
	if proc.Find() == nil {
		dpi, _, _ := proc.Call(hwnd)
		if dpi >= 48 && dpi <= 768 {
			d["dpi"] = dpi
		}
	}
	mon, _, _ := user.NewProc("MonitorFromWindow").Call(hwnd, 0)
	if mon == 0 {
		return
	}
	var info struct {
		Size  uint32
		Rect  [8]int32
		Flags uint32
		Name  [32]uint16
	}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := user.NewProc("GetMonitorInfoW").Call(mon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return
	}
	var mode [220]byte // DEVMODEW, dmSize / dmPelsWidth / dmPelsHeight
	mode[68] = 220
	if ok, _, _ := user.NewProc("EnumDisplaySettingsW").Call(uintptr(unsafe.Pointer(&info.Name[0])), 0xffffffff, uintptr(unsafe.Pointer(&mode))); ok != 0 {
		w, h := *(*uint32)(unsafe.Pointer(&mode[172])), *(*uint32)(unsafe.Pointer(&mode[176]))
		if w > 0 && w <= 32768 && h > 0 && h <= 32768 {
			d["width_px"] = w
			d["height_px"] = h
		}
	}
}

//go:uintptrescapes
func com(o uintptr, slot int, args ...uintptr) int32 {
	vt := *(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&o)))
	fn := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&vt)), slot*8))
	hr, _, _ := syscall.SyscallN(fn, append([]uintptr{o}, args...)...)
	return int32(hr)
}

type adapterDesc struct {
	Name      [128]uint16
	Vendor    uint32
	_         [3]uint32
	Dedicated uint64
	_         [2]uint64
	Local     int64 // transient DXGI LUID: only compared in this call, never serialized
	Flags     uint32
}

var deviceIID = windows.GUID{Data1: 0x54ec77fa, Data2: 0x1377, Data3: 0x44e6, Data4: [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}

func graphics(v object, drivers bool) {
	factoryIID := windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	var factory uintptr
	create := windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	if create.Find() != nil {
		return
	}
	if hr, _, _ := create.Call(uintptr(unsafe.Pointer(&factoryIID)), uintptr(unsafe.Pointer(&factory))); int32(hr) < 0 || factory == 0 {
		return
	}
	defer com(factory, 2)
	active := currentDevice(v)
	cards := []object{}
	status := "complete"
	for i := uintptr(0); i < 32; i++ {
		var a uintptr
		hr := com(factory, 12, i, uintptr(unsafe.Pointer(&a)))
		if uint32(hr) == 0x887a0002 {
			break
		}
		if hr < 0 || a == 0 {
			status = "partial"
			break
		}
		var desc adapterDesc
		if com(a, 10, uintptr(unsafe.Pointer(&desc))) < 0 {
			com(a, 2)
			status = "partial"
			continue
		}
		if desc.Flags&3 != 0 {
			com(a, 2)
			continue
		}
		used := active != 0 && desc.Local == active
		slot := len(cards)
		if slot == 4 {
			status = "truncated"
			if !used {
				com(a, 2)
				continue
			}
			slot = 3
		}
		vendor := map[uint32]string{0x8086: "intel", 0x10de: "nvidia", 0x1002: "amd", 0x5143: "qualcomm"}[desc.Vendor]
		if vendor == "" {
			vendor = "other"
		}
		name := windows.UTF16ToString(desc.Name[:])
		for _, c := range desc.Name[len(syscall.StringToUTF16(name))-1:] {
			if c != 0 {
				name = ""
				break
			}
		}
		card := object{"vendor": vendor, "model": model(vendor, name), "dedicated_mib": Unknown, "driver_umd": Unknown}
		if desc.Dedicated>>20 <= 1048576 {
			card["dedicated_mib"] = desc.Dedicated >> 20
		}
		var ver uint64
		if drivers && com(a, 9, uintptr(unsafe.Pointer(&deviceIID)), uintptr(unsafe.Pointer(&ver))) >= 0 && ver != 0 {
			parts := [4]uint16{uint16(ver >> 48), uint16(ver >> 32), uint16(ver >> 16), uint16(ver)}
			if parts[0] != 65535 && parts[1] != 65535 && parts[2] != 65535 && parts[3] != 65535 {
				card["driver_umd"] = parts
			}
		}
		com(a, 2)
		if used {
			v["render_slot"] = slot
		}
		if slot == len(cards) {
			cards = append(cards, card)
		} else {
			cards[slot] = card
		}
	}
	if status == "partial" && len(cards) == 0 {
		status = "unavailable"
	}
	v["gpus"] = cards
	v["gpu_scan"] = status
}

func readCPU(v object) {
	cpu := v["cpu"].(object)
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		var data [256]byte
		n, typ, err := key.GetValue("ProcessorNameString", data[:])
		key.Close()
		if err == nil && typ == registry.SZ && n >= 2 && n <= 256 && n%2 == 0 {
			units := unsafe.Slice((*uint16)(unsafe.Pointer(&data[0])), n/2)
			raw := string(syscall.UTF16ToString(units))
			if len(syscall.StringToUTF16(raw)) == len(units) {
				cpu["model"] = model("cpu", raw)
			}
		}
	}
}
func readRAM(v object) {
	var kb uint64
	if ok, _, _ := kernel.NewProc("GetPhysicallyInstalledSystemMemory").Call(uintptr(unsafe.Pointer(&kb))); ok != 0 && kb >= 1024 && kb/1024 <= 16777216 {
		v["ram_mib"] = kb / 1024
	}
}

// Opt-in statistics do not probe OS build, topology, drivers, disks or displays.
func samplePlatform() object {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	v := object{"cpu": object{}}
	readCPU(v)
	readRAM(v)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		graphics(v, false)
	}
	return v
}

func environment(dir string) object {
	env := object{"available_mib": "failed", "elevated": "failed", "locale": "failed", "language": "failed", "directory": "not_applicable", "revision": "failed"}
	var mem struct {
		Length, Load                                                     uint32
		Total, Available, Page, FreePage, Virtual, FreeVirtual, Extended uint64
	}
	mem.Length = uint32(unsafe.Sizeof(mem))
	if ok, _, _ := kernel.NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&mem))); ok != 0 {
		env["available_mib"] = mem.Available >> 20
	}
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		if rev, _, err := key.GetIntegerValue("UBR"); err == nil && rev < 1000000 {
			env["revision"] = rev
		}
		_ = key.Close()
	}
	var elevated, returned uint32
	if windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &returned) == nil {
		env["elevated"] = int(elevated)
	}
	for field, api := range map[string]string{"locale": "GetSystemDefaultLCID", "language": "GetUserDefaultUILanguage"} {
		if code, _, _ := kernel.NewProc(api).Call(); code > 0 && code < 1<<24 {
			env[field] = uint32(code)
		}
	}
	if dir == "" {
		return env
	}
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
		env["directory"] = "unsupported"
		return env
	}
	d := object{"length": min(32767, len(utf16.Encode([]rune(dir)))), "special": 0, "protected": 0, "read": "failed", "write": "failed"}
	for _, ch := range dir {
		if ch > 127 || strings.ContainsRune(" ()[]!#%", ch) {
			d["special"] = 1
			break
		}
	}
	for _, key := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)"} {
		if prefix := os.Getenv(key); prefix != "" && strings.HasPrefix(strings.ToLower(filepath.Clean(dir)+"\\"), strings.ToLower(filepath.Clean(prefix)+"\\")) {
			d["protected"] = 1
		}
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err == nil {
		for k, access := range map[string]uint32{"read": windows.FILE_LIST_DIRECTORY, "write": windows.FILE_WRITE_DATA} {
			h, e := windows.CreateFile(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
			if e == nil {
				d[k] = "allowed"
				_ = windows.CloseHandle(h)
			} else if e == windows.ERROR_ACCESS_DENIED {
				d[k] = "denied"
			} else if e == windows.ERROR_PATH_NOT_FOUND || e == windows.ERROR_FILE_NOT_FOUND {
				d[k] = "missing"
			}
		}
	}
	vol := object{"role": "game", "fs": Unknown, "drive": Unknown, "free_gib": Unknown, "capacity_gib": Unknown}
	volume(vol, dir)
	d["volume"] = vol
	env["directory"] = d
	return env
}
