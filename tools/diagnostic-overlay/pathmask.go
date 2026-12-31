// SPDX-License-Identifier: MIT
package main

import (
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"
)

// Apply only to main's disposable copy of the pinned MyGo module. Review
// these sites on upgrades and remove once MyGo reuses path coverage.
// An ambiguous or absent site must fail the build, never produce a partial fix.
func installPathMasks(dir string) error {
	body, err := os.ReadFile("tools/diagnostic-overlay/pathmask.txt")
	if err != nil {
		return err
	}
	for _, file := range []struct {
		path  string
		edits [][2]string
	}{
		{"internal/scene/scene.go", [][2]string{
			{"Transient bool\n\t// Restore", "Transient bool\n\t// PathMask marks immutable coverage at device resolution.\n\tPathMask bool\n\t// Restore"},
		}},
		{"ui/mask.go", [][2]string{
			{"\te.keepMask(key, img)", "\timg.PathMask = true\n\te.keepMask(key, img)"},
			// A popup's closing animation visits the same shapes next time
			// it opens. Extend only the weak index, never the pixel lifetime.
			{"type pathClip struct {", "type pathClip struct {\n\tpath bool"},
			{"&pathClip{img: weak.Make(img),", "&pathClip{path: img.PathMask, img: weak.Make(img),"},
			{"if img := c.img.Value(); img != nil {", `if img := c.img.Value(); img != nil {
			// For a path the normal sweep would have forgotten, share
			// just its pixels. Keep the original sequence of texture IDs
			// so clip slots and sampling coordinates stay unchanged.
			if c.path && c.used+1 < ps.swept {
				img = scene.NewImageRGBA(img.W, img.H, img.Pix)
				img.PathMask = true
				c.img = weak.Make(img)
			}`},
			{"for k, c := range ps.clips {\n\t\t\tif c.used+1 < e.paints {", `// Keep a short history for repeating transitions. Above the
		// budget revert to the normal sweep for the entire paint.
		remember := len(ps.clips) <= 64
		for k, c := range ps.clips {
			if remember && c.path && c.used+96 >= e.paints {
				continue
			}
			if c.used+1 < e.paints {`},
		}},
		{"internal/gpu/transform.go", [][2]string{
			{"image  *scene.Image\n\t// frame", "image  *scene.Image\n\tborrowed bool\n\t// frame"},
			{"m.image = raster.ClipMask(m.image, eff, m.area)", `if !m.borrowPath(eff) {
				// Reuse the texture ID, but never write through the path's pixels.
				if m.borrowed {
					m.image.Pix, m.image.W, m.image.H = nil, 0, 0
					m.borrowed = false
				}
				m.image = raster.ClipMask(m.image, eff, m.area)
			}`},
			{"// maskArea returns the frame pixels", string(body) + "\n\n// maskArea returns the frame pixels"},
		}},
	} {
		path := filepath.Join(dir, file.path)
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		code := strings.ReplaceAll(string(src), "\r\n", "\n")
		for _, edit := range file.edits {
			if strings.Count(code, edit[0]) != 1 {
				return fmt.Errorf("review MyGo path masks in %s: expected one %q", file.path, edit[0])
			}
			code = strings.Replace(code, edit[0], edit[1], 1)
		}
		formatted, err := format.Source([]byte(code))
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, formatted, 0600); err != nil {
			return err
		}
	}
	copyFile("tools/diagnostic-overlay/pathmask_test.txt", filepath.Join(dir, "internal/gpu/noyabox_pathmask_test.go"))
	copyFile("tools/diagnostic-overlay/pathhistory_test.txt", filepath.Join(dir, "ui/noyabox_pathhistory_test.go"))
	return nil
}
