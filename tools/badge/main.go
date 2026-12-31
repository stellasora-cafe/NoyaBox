// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

// Command badge precomputes the launcher's existing Catmull-Rom UI mark.
// Run with go generate ./toolbox. The window and tray use the original PNG.
package main

import (
	"compress/zlib"
	"image"
	"image/png"
	"log"
	"os"

	"golang.org/x/image/draw"
)

func main() {
	f, err := os.Open("noyabox.png")
	if err != nil {
		log.Fatal(err)
	}
	src, err := png.Decode(f)
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	dst := image.NewRGBA(image.Rect(0, 0, 160, 160))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	// Encode premultiplied bytes directly: round-tripping straight alpha
	// through another PNG can change translucent edge pixels.
	out, err := os.Create("badge.rgba.zlib")
	if err != nil {
		log.Fatal(err)
	}
	w := zlib.NewWriter(out)
	if _, err := w.Write(dst.Pix); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
}
