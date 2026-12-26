// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func steamFixtureFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSteamShortcutIDs(t *testing.T) {
	id := shortcutAppID(`"D:\Games\xtlr.exe"`, "星塔旅人")
	game := shortcutGameID(id)
	if id != 3524324971 || game != 15136860490954702848 {
		t.Fatal(id, game)
	}
}

func TestSteamShortcutsKeepSeparateRegions(t *testing.T) {
	// Reusing a path for a different package must not change its old entry.
	dir := t.TempDir()
	var old []byte
	ids := make(map[uint32]launcherRegion)
	for _, r := range launcherRegions {
		profile := r.profile()
		data, id, _, err := shortcutData(old, profile, dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if other, duplicate := ids[id]; duplicate {
			t.Fatalf("%s and %s share Steam app ID %d", r, other, id)
		}
		ids[id] = r
		if old != nil && !bytes.HasPrefix(data, old[:len(old)-2]) {
			t.Fatalf("%s changed a different server's shortcut", r)
		}
		launch := "--launch-game"
		if r == regionCN || r == regionJP || r == regionBili {
			launch = "--launch-protected"
		}
		want := "LaunchOptions\x00--region " + string(r) + " " + launch + " --from-steam\x00"
		if !bytes.Contains(data, []byte(want)) {
			t.Fatalf("%s is missing %q", r, want)
		}
		old = data
	}
	for id, r := range ids {
		data, again, _, err := shortcutData(old, r.profile(), dir, "")
		if err != nil || again != id || !bytes.Equal(old, data) {
			t.Fatalf("%s registration changed on refresh, id=%d want=%d: %v", r, again, id, err)
		}
	}
}

func TestSteamShortcutRawVDF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, cnProfile.executable)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	storedPath := dir + string(filepath.Separator) + "nested" + string(filepath.Separator) + ".." + string(filepath.Separator) + cnProfile.executable
	if runtime.GOOS == "windows" {
		storedPath = strings.ToUpper(storedPath)
	}
	const storedID = "\x78\x56\x34\x92"
	const appID = 0x92345678
	const gameID = 0x9234567802000000
	fixture := []byte("\x00shortcuts\x00" +
		"\x000\x00" +
		"\x02appid\x00\x11\x22\x33\x84" +
		"\x01appname\x00星塔旅人\x00" +
		"\x01Exe\x00\"" + filepath.Join(dir, "other", cnProfile.executable) + "\"\x00" +
		"\x00tags\x00\x010\x00Favorite\x00\x08" +
		"\x08" +
		"\x004\x00" +
		"\x02AppID\x00" + storedID +
		"\x01AppName\x00Stella Shortcut\x00" +
		"\x01eXE\x00" + storedPath + "\x00" +
		"\x01StartDir\x00\"" + dir + "\"\x00" +
		"\x01icon\x00" + path + "\x00" +
		"\x01LaunchOptions\x00-old\x00" +
		"\x02LastPlayTime\x00\x40\xe2\x01\x00" +
		"\x00tags\x00\x010\x00RPG\x00\x08" +
		"\x05wide\x00A\x00\x00\x00" +
		"\x03float\x00\x01\x02\x03\x04" +
		"\x07uint64\x00\x01\x00\x00\x00\x00\x00\x00\x08" +
		"\x08\x08\x08")

	updated, id, game, err := shortcutData(fixture, cnProfile, dir, "-new")
	if err != nil || id != appID || game != gameID {
		t.Fatalf("update = %08x, %016x, %v", id, game, err)
	}
	want := bytes.Replace(fixture, []byte("Stella Shortcut\x00"), []byte("星塔旅人\x00"), 1)
	want = bytes.Replace(want, []byte("\x01eXE\x00"+storedPath+"\x00"), []byte("\x01eXE\x00\""+exe+"\"\x00"), 1)
	want = bytes.Replace(want, []byte("-old\x00"), []byte("--region cn --launch-protected --from-steam -new\x00"), 1)
	if !bytes.Equal(updated, want) {
		t.Fatal("path-matched update changed unrelated VDF bytes")
	}
	same, _, _, err := shortcutData(updated, cnProfile, dir, "-new")
	if err != nil || !bytes.Equal(same, updated) {
		t.Fatal("unchanged shortcut failed round trip", err)
	}
	thirdDir := filepath.Join(dir, "third")
	third, thirdID, _, err := shortcutData(updated, cnProfile, thirdDir, "")
	if err != nil || !bytes.HasPrefix(third, updated[:len(updated)-2]) {
		t.Fatal("registering a same-titled third installation changed the existing shortcuts", err)
	}
	thirdExe := "\"" + exe + "\""
	if thirdID != shortcutAppID(thirdExe, "星塔旅人") || !bytes.Contains(third, []byte("\x01Exe\x00"+thirdExe+"\x00")) {
		t.Fatal("missing newly registered shortcut")
	}
	zeroID := bytes.Replace(fixture, []byte(storedID), []byte{0, 0, 0, 0}, 1)
	_, id, game, err = shortcutData(zeroID, cnProfile, dir, "-new")
	if err != nil || id != shortcutAppID("\""+exe+"\"", "星塔旅人") || game != shortcutGameID(id) {
		t.Fatalf("repair zero appid = %08x, %016x, %v", id, game, err)
	}
	if _, _, _, err := shortcutData(updated[:len(updated)-1], cnProfile, dir, ""); err == nil {
		t.Fatal("accepted truncated VDF")
	}
}

func TestSteamAccount(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"0", "1", "2", "other", "4294967296"} {
		steamFixtureFile(t, filepath.Join(root, "userdata", id, "config", "test"), nil)
	}
	path := filepath.Join(root, "config", "loginusers.vdf")
	steamFixtureFile(t, path, []byte(`"users" { "76561197960265729" { "MostRecent" "1" "Timestamp" "10" } "76561197960265730" { "MostRecent" "0" "Timestamp" "20" } }`))
	dir, err := steamUser(root, 0)
	if err != nil || filepath.Base(dir) != "1" {
		t.Fatal(dir, err)
	}
	dir, err = steamUser(root, 2)
	if err != nil || filepath.Base(dir) != "2" {
		t.Fatal(dir, err)
	}
	for _, loginUsers := range []string{
		`"users" {}`,
		`"users" { "76561197960265729" { "MostRecent" "1" "Timestamp" "10" } "76561197960265730" { "MostRecent" "1" "Timestamp" "20" } }`,
		`"users" { "76561197960265729" { "MostRecent" "1" }`,
	} {
		steamFixtureFile(t, path, []byte(loginUsers))
		if dir, err := steamUser(root, 0); err == nil || !strings.Contains(err.Error(), "请先登录目标 Steam 账号") {
			t.Fatalf("ambiguous accounts: %q, %v", dir, err)
		}
	}
	single := t.TempDir()
	for _, id := range []string{"0", "2", "other", "4294967296"} {
		steamFixtureFile(t, filepath.Join(single, "userdata", id, "config", "test"), nil)
	}
	dir, err = steamUser(single, 0)
	if err != nil || filepath.Base(dir) != "2" {
		t.Fatal(dir, err)
	}
}

func TestSteamLaunchMode(t *testing.T) {
	dir := t.TempDir()
	if readLaunchMode(dir) != "direct" {
		t.Fatal("initial mode")
	}
	for _, mode := range []string{"steam", "direct"} {
		if err := saveLaunchMode(dir, mode); err != nil || readLaunchMode(dir) != mode {
			t.Fatal(mode, err)
		}
	}
	steamFixtureFile(t, filepath.Join(dir, "stella-launch-mode"), []byte("unknown"))
	if readLaunchMode(dir) != "direct" {
		t.Fatal("invalid mode")
	}
}

func cachedSteamImage(t *testing.T, dir string) {
	img := image.NewRGBA(image.Rect(0, 0, 12, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 12; x++ {
			img.SetRGBA(x, y, color.RGBA{77, 98, 167, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	steamFixtureFile(t, filepath.Join(dir, "stella-background"), b.Bytes())
}

func TestSteamArtwork(t *testing.T) {
	dir := t.TempDir()
	cachedSteamImage(t, dir)
	grid := filepath.Join(dir, "grid")
	if err := cnProfile.steamArtwork(context.Background(), dir, grid, 123, false); err != nil {
		t.Fatal(err)
	}
	for suffix, want := range map[string]image.Point{"p": {600, 900}, "": {920, 430}, "_hero": {1920, 620}, "_logo": {1024, 260}} {
		path := filepath.Join(grid, "123"+suffix+".png")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil || img.Bounds().Size() != want {
			t.Fatal(suffix, err)
		}
		if suffix == "_logo" {
			hasTitle := false
			_, _, _, a := img.At(0, 0).RGBA()
			if a != 0 {
				t.Fatal("opaque logo background")
			}
			for y := 0; y < want.Y; y++ {
				for x := 0; x < want.X; x++ {
					_, _, _, a = img.At(x, y).RGBA()
					if a == 65535 {
						hasTitle = true
						break
					}
				}
			}
			if !hasTitle {
				t.Fatal("empty logo")
			}
		} else {
			if !reflect.DeepEqual(color.RGBAModel.Convert(img.At(1, 1)), color.RGBA{77, 98, 167, 255}) {
				t.Fatal("missing cached artwork", suffix)
			}
		}
	}
	path := filepath.Join(grid, "123.png")
	steamFixtureFile(t, path, []byte("custom"))
	if err := cnProfile.steamArtwork(context.Background(), dir, grid, 123, false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "custom" {
		t.Fatal("replaced user artwork")
	}
}

func TestSteamBackgroundMatchesLauncher(t *testing.T) {
	dir := t.TempDir()
	widths := make(map[launcherRegion]int)
	for i, r := range launcherRegions {
		if r == regionBili {
			continue
		}
		widths[r] = i + 1
		img := image.NewRGBA(image.Rect(0, 0, widths[r], 1))
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		steamFixtureFile(t, r.profile().backgroundPath(dir), b.Bytes())
	}
	widths[regionBili] = widths[regionCN]
	for _, r := range launcherRegions {
		got := r.profile().steamBackground(t.Context(), dir)
		if got == nil || got.Bounds().Dx() != widths[r] {
			t.Errorf("wrong %s background", r)
		}
	}
}

func TestJPProtectedSteamShortcut(t *testing.T) {
	dir := t.TempDir()
	args := "--data-dir test"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range []regionProfile{jpProfile, cnProfile} {
		b, id, _, err := shortcutData(nil, profile, dir, args)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"Exe\x00\"" + exe + "\"\x00",
			"LaunchOptions\x00--region " + string(profile.id) + " --launch-protected --from-steam " + args + "\x00",
		} {
			if !bytes.Contains(b, []byte(want)) {
				t.Fatalf("%s missing %q", profile.id, want)
			}
		}
		// Migrate an existing direct shortcut while keeping artwork and Steam's app ID.
		old := bytes.Replace(b, []byte("Exe\x00\""+exe+"\""), []byte("Exe\x00\""+filepath.Join(dir, profile.executable)+"\""), 1)
		migrated, nextID, _, err := shortcutData(old, profile, dir, args)
		if err != nil || nextID != id || !bytes.Equal(migrated, b) {
			t.Fatal(profile.id, nextID, err)
		}
		// Update a moved toolbox shortcut (e.g. stale `go run` temp binary) in-place without duplicating.
		stale := bytes.Replace(b, []byte("Exe\x00\""+exe+"\""), []byte("Exe\x00\""+filepath.Join(dir, "go-build123", "ss-cafe-tool.exe")+"\""), 1)
		updated, updatedID, _, err := shortcutData(stale, profile, dir, args)
		if err != nil || updatedID != id || !bytes.Equal(updated, b) {
			t.Fatalf("%s moved-exe update failed: id=%x want=%x err=%v", profile.id, updatedID, id, err)
		}
	}
}
