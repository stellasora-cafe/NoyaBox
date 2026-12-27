package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellasora-cafe/noyabox/jploc"
)

func TestAdaptiveFullCatalog(t *testing.T) {
	oldRegion := region
	region = "CN"
	t.Cleanup(func() { region = oldRegion })
	hash := strings.Repeat("a", 64)
	for _, diff := range []string{`"diff_no":0,`, "", `"diff_no":null,`, `"diff_no":-1,`, `"diff_no":100001,`} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, err := w.Create("plan.json")
		if err != nil {
			t.Fatal(err)
		}
		_, err = fmt.Fprintf(f, `{%s"schema":1,"region":"CN","game_version":"3.0.0","client":"3.0.0","res_ver":"888","revision":1,"catalog_sha256":%q,
			"files":[{"path":"Persistent_Store/AssetBundles/art.unity3d","layer":"disc","patched_size":1,"original_sha256":%q,"patched_sha256":%q}]}`,
			diff, hash, hash, strings.Repeat("b", 64))
		if err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		a, err := readPlan(z, jploc.CNUncensorProfile())
		if diff != `"diff_no":0,` {
			if err == nil {
				t.Errorf("accepted invalid diff %q", diff)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		s := jploc.AdaptiveSnapshot{CatalogSHA256: hash, Local: jploc.LocalInfo{
			Tag: "StellaSora_CN", GameVersion: "3.0.0", PrefsGameVersion: "3.0.0", ClientVersion: "3.0.0",
			LauncherVersion: "3.0.0", DiffNo: "0", ServerRevision: 1, ResVer: "888",
		}}
		if err := a.gate(s, true); err != nil {
			t.Fatal(err)
		}
		s.CatalogSHA256 = strings.Repeat("b", 64)
		if a.gate(s, true) == nil {
			t.Fatal("wrong full catalog accepted")
		}
	}
}

func TestAdaptiveReleasePolicy(t *testing.T) {
	a := plan{Game: "2.3.0", Client: "2.0.0", Revision: 157, Res: "2612211928", Diff: 15, Region: "JP", Catalog: strings.Repeat("a", 64)}
	pre := jploc.AdaptiveSnapshot{Maintenance: true, CatalogSHA256: a.Catalog, Local: jploc.LocalInfo{GameVersion: a.Game, ClientVersion: a.Client, PrefsGameVersion: a.Game, LauncherVersion: a.Client, ServerRevision: a.Revision, ResVer: a.Res, DiffNo: "15", Tag: "StellaSora_JP"}}
	if a.gate(pre, false) != nil || a.gate(pre, true) == nil {
		t.Fatal("maintenance baseline must be check-only")
	}
	opened := pre
	opened.Maintenance = false
	if err := a.gate(opened, true); err != nil {
		t.Fatal(err)
	}
	late := pre
	late.Local.ResVer = "2612220001"
	late.Local.DiffNo = "16"
	late.Local.ServerRevision++
	late.CatalogSHA256 = strings.Repeat("b", 64)
	if err := a.gate(late, true); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*jploc.AdaptiveSnapshot){
		func(s *jploc.AdaptiveSnapshot) { s.Local.DiffNo = "14" },
		func(s *jploc.AdaptiveSnapshot) { s.Local.Tag = "StellaSora_CN" },
		func(s *jploc.AdaptiveSnapshot) { s.Local.PrefsGameVersion = "2.2.0" },
		func(s *jploc.AdaptiveSnapshot) { s.Local.GameVersion = "2.4.0" },
		func(s *jploc.AdaptiveSnapshot) { s.Local.DiffNo = "16" },
		func(s *jploc.AdaptiveSnapshot) { s.Local.ResVer = "0" },
		func(s *jploc.AdaptiveSnapshot) { s.Local.ServerRevision-- },
		func(s *jploc.AdaptiveSnapshot) { s.CatalogSHA256 = "wrong" },
		func(s *jploc.AdaptiveSnapshot) { s.Local.LauncherVersion = "1.9.0" },
	} {
		s := opened
		mutate(&s)
		if a.gate(s, true) == nil {
			t.Errorf("accepted %+v", s.Local)
		}
	}
}

func TestAdaptiveRouting(t *testing.T) {
	for _, p := range []jploc.Profile{jploc.JPProfile(), jploc.CNUncensorProfile()} {
		isJP := p.GameTag == "StellaSora_JP"
		base := jploc.File{Path: p.DataDirName + "/StreamingAssets/InstallResource/art.unity3d", Layer: "disc"}
		if isJP {
			base.Layer = "ui_art_install"
		}
		hot := jploc.File{Path: "Persistent_Store/AssetBundles/art.unity3d", Layer: strings.Replace(base.Layer, "_install", "_persistent", 1)}
		a := plan{Files: []jploc.File{base}}
		if err := a.checkFiles(p, []jploc.File{base}); err != nil {
			t.Fatal(err)
		}
		if a.checkFiles(p, nil) == nil {
			t.Fatal("missing base accepted")
		}
		if ok := a.checkFiles(p, []jploc.File{hot}) == nil; ok == isJP {
			t.Fatalf("hot only: %v", p.GameTag)
		}
		if ok := a.checkFiles(p, []jploc.File{base, hot}) == nil; ok != isJP {
			t.Fatalf("hot plus install: %v", p.GameTag)
		}
		if a.checkFiles(p, []jploc.File{base, base}) == nil {
			t.Fatal("duplicate accepted")
		}
		other := hot
		other.Path = "Persistent_Store/AssetBundles/extra.unity3d"
		if a.checkFiles(p, []jploc.File{base, other}) == nil {
			t.Fatal("unplanned asset accepted")
		}
		a.Files = []jploc.File{hot, base}
		if err := a.checkFiles(p, []jploc.File{base, hot}); err != nil {
			t.Fatal(err)
		}
		if a.checkFiles(p, []jploc.File{base}) == nil || a.checkFiles(p, []jploc.File{hot}) == nil {
			t.Fatal("missing target")
		}
	}
}

func archiveWith(t *testing.T, paths ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, n := range paths {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte("runtime")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPinnedRuntime(t *testing.T) {
	dir := t.TempDir()
	data := archiveWith(t, "runtime.exe", "app/runtime.py")
	file := filepath.Join(dir, "runtime.pack")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := checkedZip(src, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong checksum accepted")
	}
	z, err := checkedZip(src, fmt.Sprintf("%x", sha256.Sum256(data)))
	if err != nil {
		t.Fatal(err)
	}
	if err = extractRuntime(filepath.Join(dir, "safe"), z); err != nil {
		t.Fatal(err)
	}
	for i, paths := range [][]string{{"../external.py"}, {"a/b", "a/b"}, {"C:/x"}, {"a\\b"}, {"/x"}, {"a:stream"}, {"./x"}} {
		data := archiveWith(t, paths...)
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err == nil && extractRuntime(filepath.Join(dir, fmt.Sprint(i)), z) == nil {
			t.Errorf("accepted %q", paths)
		}
	}
	if _, err = os.Stat(filepath.Join(dir, "external.py")); !os.IsNotExist(err) {
		t.Error("unsafe write")
	}
}
