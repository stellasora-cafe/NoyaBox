package jploc

import (
	"os"
	"strings"
)

type ModuleSize struct {
	Count int
	Bytes int64
}
type CachedReleaseSummary struct {
	ReleaseID, GameVersion, ResVer string
	ModuleSizes                    map[string]ModuleSize
}

// CachedCatalog returns the valid cached release with the greatest numeric resource version.
// Release IDs break ties for multiple builds of the same version.
func (m *Manager) CachedCatalog() (CachedReleaseSummary, bool) {
	var latest CachedReleaseSummary
	entries, _ := os.ReadDir(m.path("cache", "releases"))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		f, err := os.Open(m.path("cache", "releases", entry.Name(), "manifest.json"))
		if err != nil {
			continue
		}
		manifest, err := decodeManifestFor(f, m.effectiveProfile())
		f.Close()
		if err != nil {
			continue
		}
		rev, prev := strings.TrimLeft(manifest.ResVer, "0"), strings.TrimLeft(latest.ResVer, "0")
		if len(rev) < len(prev) || len(rev) == len(prev) && rev < prev {
			continue
		}
		latest = CachedReleaseSummary{entry.Name(), manifest.GameVersion, manifest.ResVer, map[string]ModuleSize{}}
		for _, file := range manifest.Files {
			module := m.effectiveProfile().ModuleFor(file.Layer)
			size := latest.ModuleSizes[module]
			size.Count++
			size.Bytes += file.PatchedSize
			latest.ModuleSizes[module] = size
		}
	}
	return latest, latest.ReleaseID != ""
}
