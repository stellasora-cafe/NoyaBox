// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
	"golang.org/x/image/draw"
)

func TestSharedWallpaperTransitions(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+3] = 240, 255
	}
	p := &panel{animateUI: true, region: regionCN, background: ui.NewBitmap(src)}
	v := ui.NewTester(func() {
		p.bindView()
		ui.Dynamic(func() { p.wallpaperView(p.signals.wallpaper.Get()) })
	}, 160, 90)
	defer v.Close()
	v.Advance(time.Second)
	for _, id := range []launcherRegion{regionBili, regionCN} {
		baseline := bytes.Clone(v.Image().Pix)
		p.region = id
		p.publish()
		v.Frame()
		v.Advance(wallpaperMotion / 3)
		if !v.Animating() || bytes.Equal(v.Image().Pix, baseline) {
			t.Fatalf("missing crossfade for shared wallpaper on %s: animating=%v, first pixels %v -> %v", id, v.Animating(), baseline[:4], v.Image().Pix[:4])
		}
		v.Advance(wallpaperMotion)
		if !bytes.Equal(v.Image().Pix, baseline) || v.Animating() {
			t.Fatalf("wallpaper failed to settle on %s", id)
		}
	}
}

func TestBadgeMatchesOriginalScale(t *testing.T) {
	src, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		t.Fatal(err)
	}
	want := image.NewRGBA(image.Rect(0, 0, 160, 160))
	draw.CatmullRom.Scale(want, want.Bounds(), src, src.Bounds(), draw.Src, nil)
	if got := readBadge(); got == nil || !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("badge differs from the original pixels; run go generate ./toolbox")
	}
}

func TestArtworkExactLength(t *testing.T) {
	for _, size := range []int64{-1, 0, 2, 4, maxArtworkBytes + 1} {
		if _, err := readArtworkBytes(bytes.NewReader([]byte("abc")), size); err == nil {
			t.Errorf("accepted size %d", size)
		}
	}
	if b, err := readArtworkBytes(bytes.NewReader([]byte("abc")), 3); err != nil || string(b) != "abc" {
		t.Fatal(b, err)
	}
	path := filepath.Join(t.TempDir(), "slot")
	if err := os.WriteFile(path, make([]byte, 65), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxArtworkBytes+65); err != nil {
		t.Fatal(err)
	}
	if b, invalid := readBanner(path, "url"); b != nil || !invalid {
		t.Fatal("oversized slot accepted")
	}
	if _, err := readWallpaper(path); err == nil {
		t.Fatal("oversized wallpaper accepted")
	}
}

func artPNG(t *testing.T, r byte) []byte {
	t.Helper()
	src := image.NewNRGBA(image.Rect(0, 0, 39, 31))
	src.SetNRGBA(9, 8, color.NRGBA{r, 11, 5, 234})
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSharedArtworkAndReplacement(t *testing.T) {
	index := new(artworkIndex)
	data := artPNG(t, 77)
	sum := sha256.Sum256(data)
	results := make([]*ui.Bitmap, 24)
	var group sync.WaitGroup
	for i := range results {
		group.Go(func() {
			b, err := index.decode(bytes.Clone(data), sum)
			if err != nil {
				t.Error(err)
			}
			results[i] = b
		})
	}
	group.Wait()
	for _, result := range results {
		if result == nil || result != results[0] {
			t.Fatal("concurrent decodes did not share")
		}
	}
	for i := range 72 {
		other := artPNG(t, byte(i))
		b, err := index.decode(other, sha256.Sum256(other))
		if err != nil || b == results[0] || len(index.slots) > 64 {
			t.Fatal("stale image or unbounded index", err)
		}
	}
	if w, h := results[0].Size(); w != 39 || h != 31 {
		t.Fatal("outgoing image invalidated")
	}
}

func TestArtworkIndexDoesNotRetainPixels(t *testing.T) {
	index := new(artworkIndex)
	data := artPNG(t, 4)
	sum := sha256.Sum256(data)
	ref := func() weak.Pointer[ui.Bitmap] {
		img, err := index.decode(data, sum)
		if err != nil {
			t.Fatal(err)
		}
		return weak.Make(img)
	}()
	// For this ownership test only. Production and external sampling never
	// request collection.
	for range 3 {
		runtime.GC()
		if ref.Value() == nil {
			break
		}
	}
	if ref.Value() != nil {
		t.Fatal("index retained discarded artwork")
	}
	if b, err := index.decode(data, sum); err != nil || b == nil {
		t.Fatal("failed to recreate bitmap", err)
	}
}

func TestArtworkPreservesFullPixels(t *testing.T) {
	data := artPNG(t, 181)
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var j, g bytes.Buffer
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&g, img, nil); err != nil {
		t.Fatal(err)
	}
	for _, src := range [][]byte{data, j.Bytes(), g.Bytes(), cafeAvatarData} {
		ref, err := ui.DecodeBitmap(src)
		if err != nil {
			t.Fatal(err)
		}
		w, h := ref.Size()
		control := ui.NewTester(func() { ui.Image(ref) }, float32(w), float32(h))
		want := bytes.Clone(control.Image().Pix)
		control.Close()
		got, err := decodeArtwork(bytes.Clone(src))
		if err != nil {
			t.Fatal(err)
		}
		cover, err := decodeTrackerImage(bytes.Clone(src))
		if err != nil {
			t.Fatal(err)
		}
		for _, bitmap := range []*ui.Bitmap{got, cover.(*ui.Bitmap)} {
			if x, y := bitmap.Size(); x != w || y != h {
				t.Fatal("size changed")
			}
			for range 2 {
				tt := ui.NewTester(func() { ui.Image(bitmap) }, float32(w), float32(h))
				if !bytes.Equal(tt.Image().Pix, want) {
					t.Fatal("redraw changed pixels")
				}
				tt.Close()
				bitmap.ReleasePixels()
			}
		}
	}
	if _, err := decodeTrackerImage([]byte(`<svg width="10" height="10"><circle cx="3" cy="3" r="1"/></svg>`)); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeTrackerImage([]byte("bad image")); err == nil {
		t.Fatal("invalid image accepted")
	}
}

func TestCalendarDropsUnreferencedCovers(t *testing.T) {
	img := launcherLogo()
	s := trackerController{images: map[string]ui.ImageSource{"kept": img, "old": img, "pending": nil}}
	s.loadImages([]tracker.CalendarItem{{Cover: "kept"}, {Cover: "pending"}})
	if len(s.images) != 2 || s.images["kept"] != img {
		t.Fatal("removed a current cover or retained an obsolete one")
	}
	s.loadImages(nil)
	if len(s.images) != 0 {
		t.Fatal("empty calendar retained images")
	}
}

// Supports manually repeating the CPU restore path of a lost GPU texture.
func BenchmarkArtworkRedraw(b *testing.B) {
	path := os.Getenv("NOYABOX_PERF_WALLPAPER")
	if path == "" {
		b.Skip("set NOYABOX_PERF_WALLPAPER to an isolated image")
	}
	data, err := readWallpaper(path)
	if err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"keep", "release"} {
		b.Run(mode, func(b *testing.B) {
			bitmap, err := ui.DecodeBitmap(data)
			if err != nil {
				b.Fatal(err)
			}
			w, h := bitmap.Size()
			tt := ui.NewTester(func() { ui.Image(bitmap) }, float32(w), float32(h))
			defer tt.Close()
			want := bytes.Clone(tt.Image().Pix)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if mode == "release" {
					bitmap.ReleasePixels()
				}
				tt.Frame()
				if !bytes.Equal(tt.Image().Pix, want) {
					b.Fatal("redraw differs")
				}
			}
		})
	}
}
