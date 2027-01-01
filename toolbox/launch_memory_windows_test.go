// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func TestExecutableNameMatchesWindows(t *testing.T) {
	check := func(raw []uint16, want string) {
		t.Helper()
		ref := strings.EqualFold(windows.UTF16ToString(raw), want)
		if got := sameExecutableName(raw, want); got != ref {
			t.Fatalf("%x vs %q: got %v, want %v", raw, want, got, ref)
		}
	}
	for _, name := range []string{"", "xtlr.exe", "XTLR.EXE", "StellaSora.exe", "ſtellaſora.exe", "星塔😀.exe", strings.Repeat("X", windows.MAX_PATH+1)} {
		raw := utf16.Encode([]rune(name))
		for _, want := range []string{name, strings.ToUpper(name), "StellaSora.exe", "xtlr.exe", ""} {
			check(raw, want)
			check(append(raw, 0, 0xd800), want)
		}
	}
	rng := rand.New(rand.NewPCG(23, 8))
	for range 1000 {
		raw := make([]uint16, rng.IntN(300))
		for i := range raw {
			raw[i] = uint16(rng.IntN(1 << 16))
		}
		check(raw, windows.UTF16ToString(raw))
		check(raw, "xtlr.exe")
	}
	raw := utf16.Encode([]rune("Background.exe\x00"))
	if got := testing.AllocsPerRun(1000, func() { sameExecutableName(raw, "xtlr.exe") }); got != 0 {
		t.Fatalf("ASCII match allocates %g", got)
	}
}

func BenchmarkProcessName(b *testing.B) {
	var snapshot [512][windows.MAX_PATH]uint16
	names := []string{"BackgroundHost.exe", "explorer.exe", "svchost.exe", "Code.exe", "SearchHost.exe"}
	for i := range snapshot {
		copy(snapshot[i][:], utf16.Encode([]rune(names[i%len(names)])))
	}
	for _, mode := range []string{"original", "candidate"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for i := range snapshot {
					raw := snapshot[i][:]
					if mode == "original" {
						strings.EqualFold(windows.UTF16ToString(raw), "xtlr.exe")
					} else {
						sameExecutableName(raw, "xtlr.exe")
					}
				}
			}
		})
	}
}
