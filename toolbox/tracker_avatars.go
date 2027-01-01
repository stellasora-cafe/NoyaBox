// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"hash/fnv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

type portraitKey struct {
	kind string
	id   int
}

type portraitPath struct {
	path     string
	resolved bool // A resolved key with an empty path has no portrait file.
}

// portraitCache resolves and decodes portraits off the UI thread. Each file is
// decoded once however many items share it, and keys without a file are
// remembered so frames never touch the disk.
type portraitCache struct {
	outputDir string
	notify    func()

	mu      sync.Mutex
	paths   map[portraitKey]portraitPath
	images  map[string]ui.ImageSource // nil while decoding.
	decoder chan struct{}
	pending atomic.Bool
}

func newPortraitCache(outputDir string, notify func()) *portraitCache {
	return &portraitCache{
		outputDir: outputDir, notify: notify,
		paths:   make(map[portraitKey]portraitPath),
		images:  make(map[string]ui.ImageSource),
		decoder: make(chan struct{}, 4),
	}
}

// get returns the decoded portrait, or nil while it loads or when there is
// none; missing reports that no file exists for the key.
func (pc *portraitCache) get(kind string, id int) (image ui.ImageSource, missing bool) {
	if pc == nil || id <= 0 {
		return nil, true
	}
	key := portraitKey{strings.ToLower(kind), id}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	entry, known := pc.paths[key]
	if !known {
		pc.paths[key] = portraitPath{}
		go pc.load(key)
		return nil, false
	}
	if !entry.resolved {
		return nil, false
	}
	if entry.path == "" {
		return nil, true
	}
	return pc.images[entry.path], false
}

func (pc *portraitCache) load(key portraitKey) {
	pc.decoder <- struct{}{}
	defer func() { <-pc.decoder }()
	path, data, err := tracker.ReadPortrait(pc.outputDir, key.kind, key.id)
	pc.mu.Lock()
	pc.paths[key] = portraitPath{path: path, resolved: true}
	existing, started := pc.images[path]
	if err == nil && !started {
		pc.images[path] = nil
	}
	pc.mu.Unlock()
	if err != nil {
		pc.changed()
		return
	}
	if started {
		if existing != nil {
			pc.changed()
		}
		return
	}
	image, err := decodeTrackerImage(data)
	pc.mu.Lock()
	if err != nil {
		delete(pc.images, path)
		for alias, entry := range pc.paths {
			if entry.path == path {
				pc.paths[alias] = portraitPath{resolved: true}
			}
		}
	} else {
		pc.images[path] = image
	}
	pc.mu.Unlock()
	pc.changed()
}

// Keep native-size pixels for redraw and device recreation, without also
// retaining the temporary file or embed.FS.ReadFile copy.
func decodeTrackerImage(data []byte) (ui.ImageSource, error) {
	img, err := ui.DecodeBitmapScaled(data, 0)
	if err == nil {
		return img, nil
	}
	if svg, parseErr := ui.ParseSVG(data); parseErr == nil {
		if w, h := ui.ImageSize(svg); w > 0 && h > 0 {
			return svg, nil
		}
	}
	return nil, err
}

// changed coalesces finished portraits into a single repaint.
func (pc *portraitCache) changed() {
	if pc.notify != nil && !pc.pending.Swap(true) {
		pc.notify()
	}
}

// repainted is called on the UI thread once the repaint was requested.
func (pc *portraitCache) repainted() {
	pc.pending.Store(false)
}

// forgetMissing lets portraits the engine has downloaded since appear.
func (pc *portraitCache) forgetMissing() {
	if pc == nil {
		return
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	for key, entry := range pc.paths {
		if entry.resolved && entry.path == "" {
			delete(pc.paths, key)
		}
	}
}

// emblemPortrait finds an emblem's icon: by its gem ID, else by its slot shape
// and type (assets/emblems/<slot><type>.png), else by its slot shape.
func (pc *portraitCache) emblemPortrait(e tracker.Emblem) ui.ImageSource {
	candidates := []int{e.GemID}
	if e.Slot > 0 {
		candidates = append(candidates, e.Slot*100+max(1, min(e.Type, 3)), e.Slot*100+1)
	}
	for _, id := range candidates {
		image, missing := pc.get("emblem", id)
		if image != nil || !missing {
			return image
		}
	}
	return nil
}

type avatarShape uint8

const (
	avatarRound  avatarShape = iota // Traveler portraits are drawn as circles.
	avatarSquare                    // Disc covers keep their rounded square.
	avatarIcon                      // Emblems are icons with their own outline.
)

func shapeOf(kind string) avatarShape {
	switch strings.ToLower(kind) {
	case "disc", "秘纹", "秘紋", "唱片":
		return avatarSquare
	case "emblem", "纹章", "紋章", "reward":
		return avatarIcon
	}
	return avatarRound
}

// avatar draws an item's portrait, framed by ring when it is not transparent,
// or a monogram tile while there is no portrait to show.
func (s *trackerController) avatar(kind string, id int, name string, size float32, ring style.Color) {
	ui.Dynamic(func() {
		s.p.signals.portraits.Get()
		image, _ := s.portraits.get(kind, id)
		portraitTile(image, shapeOf(kind), name, size, ring)
	})
}

func portraitTile(image ui.ImageSource, shape avatarShape, name string, size float32, ring style.Color) {
	radius := size / 2
	switch shape {
	case avatarSquare:
		radius = size * .2
	case avatarIcon:
		radius = size * .24
	}
	tile := ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Role(ui.RoleImage).Label(name)
	width := max(1.5, size/26)
	var placeholder ui.LinearGradient
	if image == nil {
		hue := monogramHue(name)
		placeholder = ui.LinearGradient{Angle: 145, Oklab: true, From: style.Oklch(.74, .09, hue), To: style.Oklch(.6, .12, hue+28)}
	}
	if shape == avatarSquare {
		smoothCover(tile, radius, image, ui.Untrack(ui.Current().Theme).Surface, placeholder, ring, width)
	} else {
		tile.Style(style.Radius(radius), style.Overflow(style.Clip))
		if ring.A > 0 {
			tile.Style(style.BorderWidth(width), style.BorderColor(ring))
		}
		if image == nil {
			tile.Style(ui.GradientFill(placeholder))
		}
	}
	if image == nil {
		tile.Children(func() {
			ui.Text(monogram(name)).Style(style.FontSize(size*.4), style.FontWeight(650), style.TextColor(style.Hex("#ffffff")), style.SingleLine(true))
		})
		return
	}
	if shape == avatarSquare {
		return
	}
	if shape != avatarIcon {

		tile.Style(style.Background(style.Palette.Surface))
	}
	tile.Children(func() {
		fit := ui.Cover
		if shape == avatarIcon {
			fit = ui.Contain
		}
		ui.Image(func() ui.ImageSource { return image }).Fit(fit).Style(style.Width(size), style.Height(size))
	})
}

func monogram(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return strings.ToUpper(string(r))
	}
	return "?"
}

func monogramHue(name string) float32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return float32(h.Sum32() % 360)
}
