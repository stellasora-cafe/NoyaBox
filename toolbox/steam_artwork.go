// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

func (p regionProfile) steamBackground(ctx context.Context, dir string) image.Image {
	if p.id == regionBili {
		p = cnProfile
	}
	path := p.backgroundPath(dir)
	load := func() image.Image {
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		config, _, err := image.DecodeConfig(f)
		if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 24_000_000 {
			return nil
		}
		if _, err = f.Seek(0, 0); err != nil {
			return nil
		}
		img, _, _ := image.Decode(f)
		return img
	}
	if img := load(); img != nil || p.api == "" {
		return img
	}
	fetch, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	p.loadBackground(fetch, dir, wallpaperPresentation{}, func(wallpaperPresentation) {})
	return load()
}

func steamTypeface() (*opentype.Font, bool, error) {
	for _, name := range []string{"msyhbd.ttc", "msyh.ttc", "simhei.ttf"} {
		dir := os.Getenv("WINDIR")
		if dir == "" {
			break
		}
		data, err := os.ReadFile(filepath.Join(dir, "Fonts", name))
		if err != nil {
			continue
		}
		c, err := opentype.ParseCollection(data)
		if err == nil {
			f, err := c.Font(0)
			if err == nil {
				return f, true, nil
			}
		}
	}
	f, err := opentype.Parse(gobold.TTF)
	return f, false, err
}

func drawSteamTitle(img *image.RGBA, face *opentype.Font, chinese bool, profile regionProfile, size, x, y int) error {
	title, sub := "星塔旅人", "STELLA SORA"
	if profile.id != regionCN {
		sub += "   /   " + profile.label
	}
	if !chinese {
		title = "STELLA SORA"
		sub = strings.ToUpper(string(profile.id))
		size = size * 72 / 100
	}
	line := func(text string, px, baseline int, ink color.RGBA) error {
		f, err := opentype.NewFace(face, &opentype.FaceOptions{Size: float64(px), DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			return err
		}
		defer f.Close()
		d := font.Drawer{Dst: img, Face: f, Src: image.NewUniform(color.NRGBA{14, 21, 43, 195}), Dot: fixed.P(x+2, baseline+3)}
		d.DrawString(text)
		d.Dot = fixed.P(x, baseline)
		d.Src = image.NewUniform(ink)
		d.DrawString(text)
		return nil
	}
	if err := line(title, size, y, color.RGBA{255, 255, 255, 255}); err != nil {
		return err
	}
	return line(sub, size/4, y+size*2/5, color.RGBA{225, 224, 247, 255})
}

func (p regionProfile) steamArtwork(ctx context.Context, dataDir, grid string, id uint32, refresh bool) error {
	if err := os.MkdirAll(grid, 0755); err != nil {
		return err
	}
	var bg image.Image
	var face *opentype.Font
	var chinese bool
	for _, a := range []struct {
		suffix     string
		w, h, size int
	}{{"p", 600, 900, 96}, {"", 920, 430, 70}, {"_hero", 1920, 620, 0}, {"_logo", 1024, 260, 146}} {
		path := filepath.Join(grid, strconv.FormatUint(uint64(id), 10)+a.suffix+".png")
		if !refresh {
			if _, err := os.Stat(path); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if face == nil {
			var err error
			face, chinese, err = steamTypeface()
			if err != nil {
				return err
			}
			if a.suffix != "_logo" {
				bg = p.steamBackground(ctx, dataDir)
			}
		}
		img := image.NewRGBA(image.Rect(0, 0, a.w, a.h))
		if a.suffix != "_logo" {
			if bg != nil {
				r := bg.Bounds()
				w, h := r.Dx(), r.Dy()
				if w*a.h > h*a.w {
					w = h * a.w / a.h
				} else {
					h = w * a.h / a.w
				}
				x, y := r.Min.X+(r.Dx()-w)/2, r.Min.Y+(r.Dy()-h)/2
				draw.CatmullRom.Scale(img, img.Bounds(), bg, image.Rect(x, y, x+w, y+h), draw.Src, nil)
			} else {
				for y := 0; y < a.h; y++ {
					for x := 0; x < a.w; x++ {
						v := float64(x)/float64(a.w)*0.65 + float64(y)/float64(a.h)*0.35
						img.SetRGBA(x, y, color.RGBA{uint8(37 + 105*v), uint8(53 + 43*v), uint8(95 + 71*v), 255})
					}
				}
			}
			if a.size > 0 {
				for y := a.h / 2; y < a.h; y++ {
					opacity := math.Pow(float64(y-a.h/2)/float64(a.h/2), 1.2)
					draw.Draw(img, image.Rect(0, y, a.w, y+1), image.NewUniform(color.NRGBA{13, 18, 42, uint8(205 * opacity)}), image.Point{}, draw.Over)
				}
			}
		}
		if a.size > 0 {
			if err := drawSteamTitle(img, face, chinese, p, a.size, a.w/16, a.h-a.size*3/4); err != nil {
				return err
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			return err
		}
		if err := steamAtomicWrite(path, b.Bytes()); err != nil {
			return err
		}
	}
	return nil
}
