//go:build mygo_automation && (devbuild || profile_test)

// The native UI automation binary must never inspect its host's hardware.
package diagnostics

func init() {
	probe = func(s Snapshot) object {
		v := blank(s.Event.Kind)
		v["windows"] = "win11"
		v["build"] = 26100
		v["gpu_scan"] = "complete"
		v["gpus"] = []object{{"vendor": "nvidia", "model": "NVIDIA GeForce RTX 4060 Laptop GPU", "dedicated_mib": 8192, "driver_umd": []int{32, 0, 15, 6094}}}
		v["renderer"] = "d3d11"
		v["render_slot"] = 0
		return v
	}
}
