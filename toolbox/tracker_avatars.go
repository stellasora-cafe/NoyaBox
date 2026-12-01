// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"hash/fnv"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/ss-cafe-tool/tracker"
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
	outputDir, assetsDir string
	notify               func()

	mu      sync.Mutex
	paths   map[portraitKey]portraitPath
	images  map[string]ui.ImageSource // nil while decoding or after a failed decode.
	decoder chan struct{}
	pending atomic.Bool
}

func newPortraitCache(outputDir, assetsDir string, notify func()) *portraitCache {
	return &portraitCache{
		outputDir: outputDir, assetsDir: assetsDir, notify: notify,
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
	path, ok := tracker.ResolvePortraitPath(pc.outputDir, pc.assetsDir, key.kind, key.id)
	pc.mu.Lock()
	pc.paths[key] = portraitPath{path: path, resolved: true}
	_, started := pc.images[path]
	if ok && !started {
		pc.images[path] = nil
	}
	pc.mu.Unlock()
	if !ok {
		pc.changed()
		return
	}
	if started {
		return // Another key already decodes this file and will announce it.
	}
	pc.decoder <- struct{}{}
	data, err := os.ReadFile(path)
	var image ui.ImageSource
	if err == nil {
		image, err = ui.DecodeImage(data)
	}
	<-pc.decoder
	if err != nil {
		return
	}
	pc.mu.Lock()
	pc.images[path] = image
	pc.mu.Unlock()
	pc.changed()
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
	case "emblem", "纹章", "紋章":
		return avatarIcon
	}
	return avatarRound
}

// avatar draws an item's portrait, framed by ring when it is not transparent,
// or a monogram tile while there is no portrait to show.
func (s *trackerController) avatar(c *ui.Context, kind string, id int, name string, size float32, ring ui.Color) {
	image, _ := s.portraits.get(kind, id)
	portraitTile(c, image, shapeOf(kind), name, size, ring)
}

func portraitTile(c *ui.Context, image ui.ImageSource, shape avatarShape, name string, size float32, ring ui.Color) {
	t := c.Theme()
	radius := size / 2
	switch shape {
	case avatarSquare:
		radius = size * .2
	case avatarIcon:
		radius = size * .24
	}
	tile := ui.Box(c).Size(size, size).Shrink(0).Radius(radius).Clip().Center().Role(ui.RoleImage).Label(name)
	if ring.A > 0 {
		tile.Border(max(1.5, size/26), ring)
	}
	if image == nil {
		hue := monogramHue(name)
		tile.LinearGradient(ui.LinearGradient{Angle: 145, Oklab: true,
			From: ui.Oklch(.74, .09, hue), To: ui.Oklch(.6, .12, hue+28)})
		tile.Children(func() {
			ui.Text(c, monogram(name)).FontSize(size * .4).FontWeight(650).TextColor(ui.Hex("#ffffff")).SingleLine()
		})
		return
	}
	if shape != avatarIcon {
		tile.Background(t.Surface)
	}
	tile.Children(func() {
		fit := ui.Cover
		if shape == avatarIcon {
			fit = ui.Contain
		}
		ui.Image(c, image).Size(size, size).Fit(fit)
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
