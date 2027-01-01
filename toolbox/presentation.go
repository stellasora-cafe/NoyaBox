// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"hash/crc64"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"weak"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

func launchBarLine(value string) string {
	value = strings.TrimSpace(value)
	if end := strings.IndexFunc(value, func(r rune) bool { return r == '\r' || r == '\n' || r == '\u0085' || r == '\u2028' || r == '\u2029' }); end >= 0 {
		value = strings.TrimRightFunc(value[:end], unicode.IsSpace)
	}
	const limit = 96
	count := 0
	for pos := range value {
		count++
		if count == limit {
			return value[:pos] + "…"
		}
	}
	return value
}

const maxArtworkBytes = 16 << 20

// Sharing follows the lifetime of the views and region entries, including
// outgoing transitions. The index never owns a bitmap. A refresh that changes
// bytes gets a new bitmap even if the campaign URL and slot stay the same.
type artworkIndex struct {
	mu    sync.Mutex
	slots map[[sha256.Size]byte]*artworkSlot
}

type artworkSlot struct {
	mu    sync.Mutex
	image weak.Pointer[ui.Bitmap]
}

var launcherArt artworkIndex

func decodeArtwork(data []byte) (*ui.Bitmap, error) {
	if len(data) > maxArtworkBytes {
		return nil, errors.New("悠星图片格式或尺寸无效")
	}
	return launcherArt.decode(data, sha256.Sum256(data))
}

func (a *artworkIndex) decode(data []byte, digest [sha256.Size]byte) (*ui.Bitmap, error) {
	a.mu.Lock()
	slot := a.slots[digest]
	if slot == nil {
		// Six regions, each with one wallpaper and up to eight banners.
		// Discard only lookup hints when campaigns rotate. No live image
		// is invalidated, even for an in-flight load.
		if a.slots == nil || len(a.slots) >= 64 {
			a.slots = make(map[[sha256.Size]byte]*artworkSlot)
		}
		slot = new(artworkSlot)
		a.slots[digest] = slot
	}
	a.mu.Unlock()

	// Only identical images wait for each other. All decoding happens on
	// the existing background loaders, before publishing to the UI thread.
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if bitmap := slot.image.Value(); bitmap != nil {
		return bitmap, nil
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(config.Width)*int64(config.Height) > 24_000_000 {
		return nil, errors.New("悠星图片格式或尺寸无效")
	}
	// Zero means native size, including EXIF orientation. Keep full pixels:
	// MyGo trims D3D textures between slides, so ReleasePixels would decode
	// again on the input/render thread. The encoded bytes can go immediately.
	bitmap, err := ui.DecodeBitmapScaled(data, 0)
	if err == nil {
		slot.image = weak.Make(bitmap)
	}
	return bitmap, err
}

func (profile regionProfile) fetchArtwork(ctx context.Context, raw string) ([]byte, error) {
	if !allowedURL(raw, profile.images) {
		return nil, errors.New("悠星图片地址无效")
	}
	response, err := get(evidence.WithClass(ctx, evidence.Artwork), raw, "")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if n := response.ContentLength; n > 0 && n <= maxArtworkBytes {
		return readArtworkBytes(response.Body, n)
	}
	return io.ReadAll(io.LimitReader(response.Body, maxArtworkBytes+1))
}

// Read once into the final allocation. Reject truncation and a file that
// grew between Stat and Read (or a response with an incorrect length).
func readArtworkBytes(r io.Reader, size int64) ([]byte, error) {
	if size < 1 || size > maxArtworkBytes {
		return nil, errors.New("悠星图片格式或尺寸无效")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	var extra [1]byte
	if _, err := io.ReadFull(r, extra[:]); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("悠星图片长度不一致")
	}
	return data, nil
}

func readWallpaper(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("悠星壁纸缓存不是普通文件")
	}
	return readArtworkBytes(f, info.Size())
}

// Optional bannerCacheObserver for builds with the carousel disk cache.
// Never infer a hit from an absent HTTP request (it may be a shared fetch).
func (regionProfile) observeBannerCache(hit, invalid bool) {
	result := evidence.CacheMiss
	if hit {
		result = evidence.CacheHit
	} else if invalid {
		result = evidence.CacheCorruptMiss
	}
	evidence.Traffic.Cache(evidence.Artwork, result)
}

type wallpaperPresentation struct {
	bitmap *ui.Bitmap
	hash   string
	notice string
}

func (profile regionProfile) backgroundPath(dataDir string) string {
	cache := filepath.Join(dataDir, "stella-background")
	if profile.id != regionCN {
		cache += "-" + string(profile.id)
	}
	return cache
}

func (profile regionProfile) loadBackground(ctx context.Context, dataDir string, current wallpaperPresentation, show func(wallpaperPresentation)) (wallpaperPresentation, bool) {
	cache := profile.backgroundPath(dataDir)
	hash := func(b []byte) string { return strconv.FormatUint(crc64.Checksum(b, checksumTable), 10) }
	if current.bitmap == nil {
		data, readErr := readWallpaper(cache)
		if bitmap, err := decodeArtwork(data); err == nil {
			current.bitmap, current.hash = bitmap, hash(data)
			show(current)
		} else if readErr == nil || !os.IsNotExist(readErr) {
			evidence.Traffic.Cache(evidence.Artwork, evidence.CacheInvalid)
		}
	}

	var config struct {
		URL        string `json:"launcher_background_img"`
		Hash       string `json:"launcher_background_img_crc64"`
		ShowNotice bool   `json:"notice_pop_open"`
		NoticeHTML string `json:"notice_content"`
	}
	if err := profile.catalogRequest(ctx, "/api/launcher/base/config", &config); err != nil {
		return current, false
	}
	current.notice = ""
	if config.ShowNotice {
		current.notice = config.NoticeHTML
	}
	if config.Hash == "" || (current.bitmap != nil && current.hash == config.Hash) {
		if config.Hash != "" {
			evidence.Traffic.Cache(evidence.Artwork, evidence.CacheHit)
		}
		return current, true
	}
	evidence.Traffic.Cache(evidence.Artwork, evidence.CacheMiss)
	show(current)
	fresh, err := profile.fetchArtwork(ctx, config.URL)
	if err != nil || hash(fresh) != config.Hash {
		if err == nil {
			evidence.Traffic.Cache(evidence.Artwork, evidence.CacheInvalid)
		}
		return current, false
	}
	bitmap, err := decodeArtwork(fresh)
	if err != nil {
		return current, false
	}
	if file, err := os.CreateTemp(dataDir, ".stella-background-*"); err == nil {
		defer os.Remove(file.Name())
		_, writeErr := file.Write(fresh)
		if errors.Join(writeErr, file.Close()) == nil && ctx.Err() == nil {
			_ = os.Rename(file.Name(), cache)
		}
	}
	current.bitmap, current.hash = bitmap, config.Hash
	return current, true
}

type announcement struct {
	dateLabel   string
	Title       string `json:"title"`
	URL         string `json:"link"`
	PublishedAt int64  `json:"publishTime"`
}

func (a announcement) publishDate(zone *time.Location) string {
	if a.PublishedAt <= 0 {
		return a.dateLabel
	}
	return time.UnixMilli(a.PublishedAt).In(zone).Format("2006/01/02")
}

type announcementGroup struct {
	Name string         `json:"typeLabel"`
	Rows []announcement `json:"rows"`
}

type eventBanner struct {
	Image *ui.Bitmap
	URL   string
}

type newsPresentation struct {
	banners   []eventBanner
	interval  time.Duration
	bannersOK bool
}

// The launcher exposes official news and limited-time banners under one catalog.
func (profile regionProfile) loadNews(ctx context.Context, dataDir string, showNews func([]announcementGroup)) (newsPresentation, error) {
	var config struct {
		Enabled  bool `json:"operations_resource_open"`
		Loop     bool `json:"banner_loop"`
		Interval int  `json:"time_interval"`
		Banners  []struct {
			Image string `json:"banner_img"`
			URL   string `json:"jump_url"`
			Start int64  `json:"start_at"`
			End   int64  `json:"end_at"`
		} `json:"operations_banner_list"`
		Notices []struct {
			Name    string `json:"notice_type"`
			Details []struct {
				Title string          `json:"notice_title"`
				URL   string          `json:"jump_url"`
				Date  json.RawMessage `json:"notice_time"`
			} `json:"notice_detail_list"`
		} `json:"notice_list"`
		News *struct {
			Code int `json:"code"`
			Data struct {
				Groups []announcementGroup `json:"news"`
			} `json:"data"`
		} `json:"news_list"`
	}
	if err := profile.catalogRequest(evidence.WithClass(ctx, evidence.News), "/api/launcher/operations/resource", &config); err != nil {
		return newsPresentation{}, err
	}
	result := newsPresentation{bannersOK: true}
	if config.Enabled && config.Loop {
		seconds := config.Interval
		if seconds <= 0 {
			seconds = 5
		}
		result.interval = time.Duration(min(seconds, 60)) * time.Second
	}
	var groups []announcementGroup
	if config.News != nil && config.News.Code == 0 {
		groups = config.News.Data.Groups
	} else {
		for _, notice := range config.Notices {
			group := announcementGroup{Name: notice.Name}
			for _, detail := range notice.Details {
				row := announcement{Title: detail.Title, URL: detail.URL}
				if err := json.Unmarshal(detail.Date, &row.dateLabel); err != nil {
					_ = json.Unmarshal(detail.Date, &row.PublishedAt)
					if row.PublishedAt > 0 && row.PublishedAt < 1e11 {
						row.PublishedAt *= 1000
					}
				}
				group.Rows = append(group.Rows, row)
			}
			groups = append(groups, group)
		}
	}
	var news []announcementGroup
	for _, group := range groups {
		var rows []announcement
		for _, row := range group.Rows {
			if row.Title != "" && allowedURL(row.URL, profile.pages) {
				rows = append(rows, row)
			}
		}
		if group.Name != "" && len(rows) != 0 {
			news = append(news, announcementGroup{group.Name, rows})
		}
	}
	showNews(news)
	if !config.Enabled {
		return result, nil
	}
	now := time.Now().Unix()
	for _, row := range config.Banners {
		if len(result.banners) == 8 {
			break
		}
		if err := ctx.Err(); err != nil {
			return newsPresentation{}, err
		}
		if !bannerActive(now, row.Start, row.End) || (row.URL != "" && !allowedURL(row.URL, profile.pages)) {
			continue
		}
		if !allowedURL(row.Image, profile.images) {
			result.bannersOK = false
			continue
		}
		slot := "stella-banner-" + string(profile.id) + "-" + strconv.Itoa(len(result.banners))
		image, err := loadBanner(ctx, dataDir, filepath.Join(dataDir, slot), row.Image, profile)
		if err != nil {
			result.bannersOK = false
			continue
		}
		result.banners = append(result.banners, eventBanner{image, row.URL})
	}
	return result, nil
}

func bannerActive(now, start, end int64) bool {
	return (start == 0 || start <= now) && (end == 0 || end >= now)
}

func (p *panel) render(ctx context.Context, update func()) {
	p.window.Update(func() {
		if ctx.Err() == nil && !p.window.IsDestroyed() {
			defer p.reports.Guard(nil, "other", string(p.region))
			update()
			p.publish()
		}
	})
}
