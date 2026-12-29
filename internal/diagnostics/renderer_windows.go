//go:build diagnostic_renderer

package diagnostics

import (
	"github.com/egoist/mygo"
	"unsafe"
)

func currentDevice(v object) (id int64) {
	mygo.InspectCurrentDevice(func(device uintptr, warp bool) {
		if warp {
			v["renderer"] = "software"
			return
		}
		v["renderer"] = "d3d11"
		var dx, adapter uintptr
		if com(device, 0, uintptr(unsafe.Pointer(&deviceIID)), uintptr(unsafe.Pointer(&dx))) < 0 {
			return
		}
		defer com(dx, 2)
		if com(dx, 7, uintptr(unsafe.Pointer(&adapter))) < 0 {
			return
		}
		defer com(adapter, 2)
		var desc adapterDesc
		if com(adapter, 8, uintptr(unsafe.Pointer(&desc))) >= 0 {
			id = desc.Local
		}
	})
	return
}
