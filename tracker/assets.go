package tracker

import (
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// ResolvePortraitPath finds a cached or bundled portrait for a tracker item.
func ResolvePortraitPath(outputDir, assetsDir, kind string, itemID int) (string, bool) {
	if itemID <= 0 {
		return "", false
	}
	var folder string
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "traveler", "traveller", "character", "旅人", "角色", "unknown":
		// Upstream also uses traveler portraits for unclassified pulls.
		folder = "travelers"
	case "disc", "秘纹", "秘紋", "唱片":
		folder = "discs"
	case "emblem", "纹章", "紋章":
		folder = "emblems"
	default:
		return "", false
	}
	name := strconv.Itoa(itemID) + ".png"
	if outputDir != "" {
		if cached := filepath.Join(outputDir, "assets", folder, name); regularFile(cached) {
			return cached, true
		}
	}
	if assetsDir != "" {
		if bundled := filepath.Join(assetsDir, folder, name); regularFile(bundled) {
			return bundled, true
		}
	}
	return "", false
}

// ResolveCharacterPortraitPath finds a cached or bundled traveler portrait by character ID.
func ResolveCharacterPortraitPath(outputDir, assetsDir string, charID int) (string, bool) {
	return ResolvePortraitPath(outputDir, assetsDir, "traveler", charID)
}

// ResolveAssetPath maps app:// resource URLs to local cache paths.
// Calendar covers prefer the engine's calendar/images cache when present.
func ResolveAssetPath(outputDir, raw string) (string, bool) {
	relative, ok := strings.CutPrefix(raw, "app://")
	if !ok || outputDir == "" {
		return "", false
	}
	if end := strings.IndexAny(relative, "?#"); end >= 0 {
		relative = relative[:end]
	}
	namespace, suffix, hasSuffix := strings.Cut(relative, "/")
	if namespace == "" {
		return "", false
	}
	if hasSuffix && namespace == "assets" {
		relative = suffix
	}
	relative, err := url.PathUnescape(relative)
	if err != nil || strings.ContainsAny(relative, "\\:") || strings.HasPrefix(relative, "/") {
		return "", false
	}
	for _, segment := range strings.Split(relative, "/") {
		if segment == ".." || (segment != "." && strings.TrimRight(segment, ". ") != segment) {
			return "", false
		}
		for _, char := range segment {
			if char < ' ' || char == 127 {
				return "", false
			}
		}
	}
	relative = path.Clean(relative)
	if relative == "." {
		return "", false
	}
	local, err := filepath.Localize(relative)
	if err != nil || !filepath.IsLocal(local) {
		return "", false
	}

	if hasSuffix && namespace == "calendar" && path.Dir(relative) == "calendar" {
		cover := filepath.Join(outputDir, "calendar", "images", filepath.Base(local))
		if regularFile(cover) {
			return cover, true
		}
	}
	return filepath.Join(outputDir, "assets", local), true
}
