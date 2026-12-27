package tracker

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"image/png"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed assets/*/*.png
var portraitAssets embed.FS

func validPortraitPNG(data []byte) bool {
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 4096*4096 {
		return false
	}
	_, err = png.Decode(bytes.NewReader(data))
	return err == nil
}

func (c *catalogView) portraits(yield func(kind string, id int) bool) {
	for _, item := range c.items {
		if item.Kind == "disc" && item.Rarity < 5 {
			continue
		}
		if !yield(item.Kind, item.ID) {
			return
		}
	}
	for _, banner := range c.banners {
		if reward := banner.ChoiceReward; reward != nil && !yield("reward", reward.ID) {
			return
		}
	}
}

func (s *store) syncMissingPortraits(ctx context.Context, client *http.Client, base *url.URL, catalog *catalogView, result *ResourcesSyncResult) {
	for kind, id := range catalog.portraits {
		if ctx.Err() != nil {
			return
		}
		key, existing, err := ReadPortrait(s.root, kind, id)
		if err == nil {
			if !strings.HasPrefix(key, "assets/") && !validPortraitPNG(existing) {
				// Allow repairing a corrupted cached portrait on disk.
			} else {
				continue
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			result.Failed++
			continue
		}
		name := path.Join("assets", portraitFolder(kind), strconv.Itoa(id)+".png")
		data, err := fetchCatalogFile(ctx, client, base.JoinPath(name).String(), 2<<20)
		if err != nil || !validPortraitPNG(data) {
			result.Failed++
			continue
		}
		if err := writeDiskFile(filepath.Join(s.root, filepath.FromSlash(name)), data); err != nil {
			result.Failed++
			continue
		}
		result.Downloaded++
	}
}

// ReadPortrait returns an override or embedded PNG and its cache key.
func ReadPortrait(outputDir, kind string, itemID int) (key string, data []byte, err error) {
	folder := portraitFolder(kind)
	if itemID <= 0 || folder == "" {
		return "", nil, fs.ErrNotExist
	}
	name := path.Join("assets", folder, strconv.Itoa(itemID)+".png")
	if outputDir != "" {
		file := filepath.Join(outputDir, filepath.FromSlash(name))
		data, err = os.ReadFile(file)
		if err == nil {
			return file, data, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", nil, err
		}
	}
	data, err = portraitAssets.ReadFile(name)
	if err != nil {
		return "", nil, err
	}
	return name, data, nil
}

func portraitFolder(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "traveler", "traveller", "character", "旅人", "角色", "unknown":
		return "travelers"
	case "disc", "秘纹", "秘紋", "唱片":
		return "discs"
	case "emblem", "纹章", "紋章":
		return "emblems"
	case "reward":
		return "rewards"
	}
	return ""
}

// ResolvePortraitPath finds a cached or bundled portrait for a tracker item.
func ResolvePortraitPath(outputDir, assetsDir, kind string, itemID int) (string, bool) {
	folder := portraitFolder(kind)
	if itemID <= 0 || folder == "" {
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

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
