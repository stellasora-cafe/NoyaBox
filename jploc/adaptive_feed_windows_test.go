package jploc

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/md5"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stellasora-cafe/noyabox/internal/packfeed"
)

func testBasePack(data []byte) packfeed.Pack {
	p := packfeed.Pack{SHA256: hash(string(data)), Size: int64(len(data))}
	for len(data) > 0 {
		n := min(len(data), int(packfeed.ChunkSize))
		p.Parts = append(p.Parts, hash(string(data[:n])))
		data = data[n:]
	}
	return p
}

func baseFixture(t *testing.T, p Profile) (*Manager, ed25519.PrivateKey, packfeed.Release, LocalInfo) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	m := NewManagerWithProfile(t.TempDir(), p)
	m.baseKey = pub
	r := packfeed.Release{Schema: 1, Region: strings.TrimPrefix(p.GameTag, "StellaSora_"), Game: "3.1.0", Client: "3.0.0", Revision: 1, Res: "311234", ServerRevision: 303, Catalog: hash("official"), Diff: 0,
		Resources: testBasePack([]byte("data")), Runtime: testBasePack([]byte("runtime"))}
	local := LocalInfo{GameVersion: r.Game, PrefsGameVersion: r.Game, Tag: p.GameTag, ClientVersion: r.Client, LauncherVersion: r.Client, ResVer: r.Res, ServerRevision: r.ServerRevision, DiffNo: "0"}
	return m, key, r, local
}

func testBaseZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		w, e := z.Create(name)
		must(t, e)
		_, e = w.Write(body)
		must(t, e)
	}
	must(t, z.Close())
	return b.Bytes()
}

func testBaseStage(t *testing.T, root string, r packfeed.Release, key ed25519.PrivateKey) []byte {
	t.Helper()
	raw, err := r.Sign(key)
	must(t, err)
	put(t, root, "packages/"+r.Filename(), string(raw))
	return raw
}

func testBaseProgress(string, int, int) {}

func TestAdaptiveLegacyParts(t *testing.T) {
	raw, err := os.ReadFile("adaptive_parts.json")
	must(t, err)
	var hashes map[string][]string
	must(t, json.Unmarshal(raw, &hashes))
	for _, profile := range []Profile{CNUncensorProfile(), BiliUncensorProfile(), JPProfile()} {
		m := NewManagerWithProfile(t.TempDir(), profile)
		old := m.legacyBase()
		for _, p := range []packfeed.Pack{old.Resources, old.Runtime} {
			if !slices.Equal(hashes[p.SHA256], p.Parts) {
				t.Fatal("incompatible historical parts", profile.Namespace)
			}
		}
		if !m.AdaptiveInfo().Matches(LocalInfo{GameVersion: "2.3.0", ClientVersion: "2.0.0"}) {
			t.Fatal("wrong historical target")
		}
	}
}

func TestAdaptiveLegacyZipLab(t *testing.T) {
	if os.Getenv("NOYABOX_LEGACY_ZIP_LAB") != "1" {
		t.Skip("requires local legacy ZIPs")
	}
	for _, profile := range []Profile{CNUncensorProfile(), JPProfile()} {
		t.Run(profile.Namespace, func(t *testing.T) {
			m := NewManagerWithProfile(t.TempDir(), profile)
			paths, err := filepath.Glob(filepath.Join("..", "build", "adaptive-230", "frozen", profile.GameTag+"_*_v2.3.0_Adaptive.zip"))
			must(t, err)
			if len(paths) != 1 {
				t.Fatal(paths)
			}
			selected, ok, err := m.ImportAdaptivePackage(t.Context(), paths[0], testBaseProgress)
			must(t, err)
			if !ok || !selected.AdaptiveCached() {
				t.Fatal("historical offline import")
			}
			if m.legacyBase().Region == "CN" && !NewManagerWithProfile(m.DataDir, BiliUncensorProfile()).AdaptiveCached() {
				t.Fatal("Bilibili cannot reuse CN ZIP")
			}
		})
	}
}

func TestAdaptiveSignedDiscovery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	server := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer server.Close()
	m, key, r, local := baseFixture(t, CNUncensorProfile())
	m.RemoteClient.BaseURL = server.URL
	// Same game, wrong client must not pick a nearby revision.
	raw := testBaseStage(t, root, r, key)
	other := local
	other.ClientVersion = "3.0.1"
	s, err := m.SelectAdaptive(ctx, other, ProbeResult{})
	if s != nil || err != nil {
		t.Fatal(s, err)
	}
	old := local
	old.GameVersion = "2.3.0"
	old.ClientVersion = "2.0.0"
	probe := ProbeResult{Source: "direct", Status: ProbeUpdate, Remote: RemoteInfo{GameVersion: r.Game, ClientVersion: r.Client}}
	initial, err := m.SelectAdaptive(ctx, old, probe)
	must(t, err)
	if initial == nil || initial.AdaptiveInfo().Game != r.Game || initial.adaptiveDir() == m.adaptiveDir() {
		t.Fatal("preload selection")
	}
	if !m.AdaptiveInfo().Matches(old) {
		t.Fatal("original manager changed")
	}
	// An update can replace only the runtime. Old cache must become ineligible.
	next := r
	next.Revision++
	next.Runtime = testBasePack([]byte("new runtime"))
	testBaseStage(t, root, next, key)
	put(t, root, "packages/"+next.Runtime.SHA256+".part0", "new runtime")
	put(t, root, "packages/"+r.Resources.SHA256+".part0", "data")
	selected, err := m.SelectAdaptive(ctx, local, ProbeResult{})
	must(t, err)
	if selected == nil || !selected.AdaptiveOnline(ctx) || selected.AdaptiveInfo().Revision != 2 || selected.adaptiveDir() == initial.adaptiveDir() || selected.adaptiveID(r.Res) == initial.adaptiveID(r.Res) {
		t.Fatal("runtime refresh ignored")
	}
	if initial.checkSelectedBase() == nil {
		t.Fatal("older selection not invalidated")
	}
	must(t, selected.DownloadAdaptive(ctx, testBaseProgress))
	if !selected.AdaptiveCached() {
		t.Fatal("missing cache")
	}
	put(t, selected.adaptiveDir(), "resources.pack", "oops")
	must(t, selected.DownloadAdaptive(ctx, testBaseProgress))
	must(t, verifyPath(filepath.Join(selected.adaptiveDir(), "resources.pack"), r.Resources.SHA256))
	bili := NewManagerWithProfile(m.DataDir, BiliUncensorProfile())
	bili.baseKey = m.baseKey
	bili.RemoteClient.BaseURL = server.URL
	shared, err := bili.SelectAdaptive(ctx, local, ProbeResult{})
	must(t, err)
	if shared == nil || !shared.AdaptiveCached() || shared.adaptiveDir() != selected.adaptiveDir() || shared.BackupRoot() == selected.BackupRoot() {
		t.Fatal("Bilibili cache isolation")
	}
	if err := initial.rememberBase(r, raw); err == nil {
		t.Fatal("accepted downgrade")
	}
	replay := next
	replay.Revision++
	put(t, root, "packages/"+replay.Filename(), string(raw))
	if s, e := m.SelectAdaptive(ctx, local, ProbeResult{}); e == nil || s != nil {
		t.Fatal("replayed earlier revision")
	}
	put(t, root, "packages/"+replay.Filename(), "{}")
	if s, e := m.SelectAdaptive(ctx, local, ProbeResult{}); e == nil || s != nil {
		t.Fatal("unsigned revision")
	}
	put(t, root, "packages/"+replay.Filename(), strings.Repeat(" ", packfeed.MaxManifest+1))
	if s, e := m.SelectAdaptive(ctx, local, ProbeResult{}); s != nil || e == nil {
		t.Fatal("oversized revision")
	}
	server.Close()
	offline, err := m.SelectAdaptive(ctx, local, ProbeResult{})
	must(t, err)
	if offline == nil || !offline.AdaptiveCached() {
		t.Fatal("offline cache unavailable")
	}
	put(t, m.baseRoot(), filepath.Join("manifests", r.Game+"-"+r.Client+".json"), "{}")
	if selected.checkSelectedBase() == nil {
		t.Fatal("modified cache accepted")
	}
}

func TestAdaptiveSignedOffline(t *testing.T) {
	ctx := t.Context()
	m, key, r, local := baseFixture(t, JPProfile())
	raw, err := r.Sign(key)
	must(t, err)
	packagePath := filepath.Join(t.TempDir(), "package.zip")
	files := map[string][]byte{"adaptive.json": raw, "resources.pack": []byte("data"), "runtime.pack": []byte("runtime"), "setup.exe": []byte("do not extract")}
	load := func(m *Manager, want bool) *Manager {
		t.Helper()
		must(t, os.WriteFile(packagePath, testBaseZip(t, files), 0600))
		selected, ok, err := m.ImportAdaptivePackage(ctx, packagePath, testBaseProgress)
		if !ok || (err == nil) != want {
			t.Fatalf("recognized=%v expected success=%v err=%v", ok, want, err)
		}
		return selected
	}
	cn := NewManagerWithProfile(t.TempDir(), CNUncensorProfile())
	cn.baseKey = m.baseKey
	load(cn, false)
	badSize := r
	badSize.Runtime.Size++
	files["adaptive.json"], err = badSize.Sign(key)
	must(t, err)
	load(m, false)
	files["adaptive.json"] = raw
	files["runtime.pack"] = []byte("INVALID")
	load(m, false)
	if cur, e := m.cachedBase(r); e != nil || cur.Revision != 0 {
		t.Fatal("bad import advanced revision", e)
	}
	files["runtime.pack"] = []byte("runtime")
	files["adaptive.json"] = []byte("{}")
	load(m, false)
	files["adaptive.json"] = raw
	files["hotfix.pack"] = []byte("unverified")
	load(m, false)
	files["signed-r1.json"] = []byte("{}")
	load(m, false)
	if cur, e := m.cachedBase(r); e != nil || cur.Revision != 0 {
		t.Fatal("bad bundled hotfix advanced revision", e)
	}
	delete(files, "hotfix.pack")
	delete(files, "signed-r1.json")
	s := load(m, true)
	if !s.AdaptiveCached() || !s.AdaptiveInfo().Matches(local) {
		t.Fatal("wrong offline selection")
	}
	if _, err = os.Stat(filepath.Join(s.adaptiveDir(), "setup.exe")); !os.IsNotExist(err) {
		t.Fatal("extracted installer")
	}
	hotfix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/packages/jp-"+r.Game+"-"+r.Resources.SHA256+"-r1.json" {
			t.Error("wrong JP revision", req.URL.Path)
		}
		http.NotFound(w, req)
	}))
	defer hotfix.Close()
	s.RemoteClient.BaseURL = hotfix.URL
	if rev, err := s.HotfixRevision(ctx); rev != 0 || err != nil {
		t.Fatal(rev, err)
	}
	next := r
	next.Revision = 2
	next.Runtime = testBasePack([]byte("other"))
	files["adaptive.json"], err = next.Sign(key)
	must(t, err)
	files["runtime.pack"] = []byte("other")
	newer := load(m, true)
	if !newer.matchesBeside(packagePath) {
		t.Fatal("matching adjacent ZIP not recognized")
	}
	files["adaptive.json"] = raw
	files["runtime.pack"] = []byte("runtime")
	load(m, false)
	if newer.matchesBeside(packagePath) {
		t.Fatal("older adjacent ZIP overrides newer runtime")
	}
	// An identical pair may be offered again in a newer signed ZIP.
	// Reusing the files must not suppress the manifest commit.
	sameFiles := next
	sameFiles.Revision++
	files["adaptive.json"], err = sameFiles.Sign(key)
	must(t, err)
	files["runtime.pack"] = []byte("other")
	pending := m.withBase(sameFiles)
	if pending.AdaptiveCached() {
		t.Fatal("pending ZIP revision incorrectly reported as cached")
	}
	load(pending, true)
	if !pending.AdaptiveCached() || newer.AdaptiveCached() {
		t.Fatal("incorrect cached revision after ZIP import")
	}
}

func TestAdaptiveFirstCatalog(t *testing.T) {
	for _, marker := range []string{"", "$BIN_DIFF_PATCH_VER:0\n"} {
		raw := "$GAME_VER:3.1.0\n$CLIENT_VER:3.0.0\n$CLIENT_VER_COMP_MODE:TARGET\n" + marker + "$RES_VER:311234\n"
		_, _, r, l := baseFixture(t, CNUncensorProfile())
		p := adaptivePlan{Game: r.Game, Client: r.Client, Region: r.Region, Res: l.ResVer, Diff: 0, Catalog: hash(raw), Revision: l.ServerRevision}
		snap := AdaptiveSnapshot{Local: l, CatalogSHA256: hash(raw)}
		must(t, p.gate(snap, true))
		snap.Maintenance = true
		if p.gate(snap, true) == nil {
			t.Fatal("preload installed during maintenance")
		}
		snap.Maintenance = false
		snap.CatalogSHA256 = hash(raw + "bad")
		if p.gate(snap, true) == nil {
			t.Fatal("wrong catalog")
		}
		b, e := normalizedCatalog([]byte(raw), l)
		must(t, e)
		if string(b) != raw {
			t.Fatal("modified first catalog")
		}
	}
}

// Optional integration uses only the locally sealed 2.3 runtime, verified before
// executing it. The game files, keys, plans and HTTP endpoints are synthetic.
func TestAdaptiveMajorVersionLab(t *testing.T) {
	if os.Getenv("NOYABOX_PACK_LAB") != "1" {
		t.Skip("requires local sealed runtime")
	}
	runtime, err := os.ReadFile("../build/adaptive-230/builds/JP/runtime.pack")
	must(t, err)
	rt := testBasePack(runtime)
	if rt.SHA256 != NewManager("").legacyBase().Runtime.SHA256 {
		t.Fatal("not the sealed test runtime")
	}
	// Change only the ZIP comment to simulate a different runtime digest,
	// keeping all code byte-identical to the verified historical runtime.
	if !bytes.Equal(runtime[len(runtime)-2:], []byte{0, 0}) {
		t.Fatal("unexpected runtime ZIP comment")
	}
	runtime[len(runtime)-2] = 3
	runtime = append(runtime, "3.1"...)
	rt = testBasePack(runtime)
	for _, profile := range []Profile{CNUncensorProfile(), BiliUncensorProfile(), JPProfile()} {
		t.Run(profile.Namespace, func(t *testing.T) {
			ctx := t.Context()
			m, key, r, local := baseFixture(t, profile)
			var dir, layer string
			switch {
			case profile.bili:
				dir = biliGame(t)
				layer = "disc"
				put(t, dir, biliPackage, `{"game_version":"3.0.0.1"}`)
			case r.Region == "JP":
				dir = game(t)
				layer = "ui_art_persistent"
			default:
				dir = cnGame(t)
				layer = "disc"
			}
			if !profile.bili {
				put(t, dir, "game-launcher-config.json", fmt.Sprintf(`{"version":"3.0.0","tag":"%s"}`, profile.GameTag))
			}
			put(t, dir, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:303\nLOCAL_CLIENT_VERSION:3.0.0\nLOCAL_GAME_VERSION:3.1.0\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:0")
			catalog := "$GAME_VER:3.1.0\n$CLIENT_VER:3.0.0\n$CLIENT_VER_COMP_MODE:TARGET\n$RES_VER:311234\nfixture.unity3d|919c8b643b7133116b02fc0d9bb7df3f|8|1|\n"
			put(t, dir, "Persistent_Store/ss_win.mani", catalog)
			r.Catalog = hash(catalog)
			f := File{Path: "Persistent_Store/AssetBundles/fixture.unity3d", Layer: layer, OriginalSHA256: hash("original"), PatchedSHA256: hash("changed"), PatchedSize: 7}
			put(t, dir, f.Path, "original")
			plan := map[string]any{"schema": 1, "game_version": r.Game, "client": r.Client, "region": r.Region, "revision": r.ServerRevision, "res_ver": r.Res, "diff_no": 0, "catalog_sha256": r.Catalog, "files": []File{f}}
			raw, err := json.Marshal(plan)
			must(t, err)
			resources := testBaseZip(t, map[string][]byte{"plan.json": raw, "payload/" + f.Path: []byte("changed")})
			r.Resources = testBasePack(resources)
			r.Runtime = rt
			signed, err := r.Sign(key)
			must(t, err)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch req.URL.Path {
				case "/meta/serverlist.html":
					w.Write(encryptedWithKey(join(num(1, 303), val(2, num(3, 1))), profile.MetaAESKey))
				case "/meta/win.html":
					md := fmt.Sprintf("%x", md5.Sum([]byte(catalog)))
					metadata := val(1, join(val(1, []byte("ss_win.mani")), val(2, []byte(md)), num(3, 303), val(4, []byte(strings.Repeat("a", 32)))))
					w.Write(encryptedWithKey(metadata, profile.MetaAESKey))
				case "/res/win/303/" + strings.Repeat("a", 32) + "/ss_win.mani":
					io.WriteString(w, catalog)
				case "/packages/" + r.Filename():
					w.Write(signed)
				case "/packages/" + r.Resources.SHA256 + ".part0":
					w.Write(resources)
				default:
					for i := range r.Runtime.Parts {
						if req.URL.Path == fmt.Sprintf("/packages/%s.part%d", rt.SHA256, i) {
							start := int64(i) * packfeed.ChunkSize
							piece := runtime[start:min(rt.Size, start+packfeed.ChunkSize)]
							w.Header().Set("Content-Length", fmt.Sprint(len(piece)))
							io.Copy(w, bytes.NewReader(piece))
							return
						}
					}
					http.NotFound(w, req)
				}
			}))
			defer server.Close()
			m.RemoteClient.BaseURL = server.URL
			m.profile.UpstreamURL = server.URL
			selected, e := m.SelectAdaptive(ctx, local, ProbeResult{})
			must(t, e)
			if selected == nil {
				t.Fatal("missing 3.1.0")
			}
			must(t, selected.DownloadAdaptive(ctx, testBaseProgress))
			for _, count := range []int{1, 0} {
				result, e := selected.ApplyAdaptive(ctx, dir, []string{profile.ModuleFor(layer)}, testBaseProgress)
				must(t, e)
				if result == nil || result.Changed != count {
					t.Fatalf("expected %d writes, got %+v", count, result)
				}
				checkFile(t, dir, f, f.PatchedSHA256)
			}
			_, e = selected.Restore(ctx, dir)
			must(t, e)
			checkFile(t, dir, f, f.OriginalSHA256)
		})
	}
}
