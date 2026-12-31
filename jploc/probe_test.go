package jploc

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func put(t *testing.T, dir, p, s string) {
	t.Helper()
	dest := filepath.Join(dir, p)
	must(t, os.MkdirAll(filepath.Dir(dest), 0755))
	must(t, os.WriteFile(dest, []byte(s), 0600))
}
func game(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	put(t, d, "StellaSora.exe", "dummy")
	put(t, d, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:152\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:2.1.0\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:9")
	put(t, d, "Persistent_Store/ss_win.mani", "$RES_VER:1234\n$GAME_VER:2.1.0")
	put(t, d, "game-launcher-config.json", `{"version":"2.0.0","tag":"StellaSora_JP"}`)
	return d
}
func num(id, n uint64) []byte { return binary.AppendUvarint(binary.AppendUvarint(nil, id<<3), n) }
func val(id uint64, b []byte) []byte {
	return append(binary.AppendUvarint(binary.AppendUvarint(nil, id<<3|2), uint64(len(b))), b...)
}
func join(bs ...[]byte) []byte { return bytes.Join(bs, nil) }
func encrypted(b []byte) []byte {
	return encryptedWithKey(b, JPProfile().MetaAESKey)
}
func encryptedWithKey(b []byte, key string) []byte {
	iv := bytes.Repeat([]byte{3}, 16)
	n := 16 - len(b)%16
	b = join(b, bytes.Repeat([]byte{byte(n)}, n))
	c, _ := aes.NewCipher([]byte(key))
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(b, b)
	return join(iv, b)
}

type upstream struct {
	rev, serverStatus                        uint64
	badHash, activeRule, offline, noManifest bool
	manifest, metaKey, serverMessage         string
}

func (u *upstream) server(t *testing.T) string {
	t.Helper()
	if u.rev == 0 {
		u.rev = 152
	}
	if u.metaKey == "" {
		u.metaKey = JPProfile().MetaAESKey
	}
	u.manifest = "$RES_VER:1000\r\n$BIN_DIFF_PATCH_VER:9\n$BIN_DIFF_PATCH_INFO:9|1234|0|0\n$CLIENT_VER:2.0.0\n$GAME_VER:2.1.0\n$CLIENT_VER_COMP_MODE:TARGET"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta/serverlist.html":
			rule := join(num(1, 3), val(2, []byte("Official")), val(3, []byte("2.0.0")), num(7, 1))
			if !u.activeRule {
				rule = append(rule, num(4, 1)...)
			}
			online := uint64(1)
			if u.offline {
				online = 0
			}
			metadata := join(num(1, u.rev), val(2, num(3, online)), val(7, rule))
			if u.serverStatus != 0 {
				metadata = join(num(3, u.serverStatus), val(4, []byte(u.serverMessage)), metadata)
			}
			w.Write(encryptedWithKey(metadata, u.metaKey))
		case "/meta/win.html":
			if u.noManifest {
				http.NotFound(w, r)
				return
			}
			h := fmt.Sprintf("%x", md5.Sum([]byte(u.manifest)))
			if u.badHash {
				h = strings.Repeat("0", 32)
			}
			metadata := join(val(1, val(1, []byte("other"))), val(1, join(val(1, []byte("ss_win.mani")), val(2, []byte(h)), num(3, 152), val(4, []byte(strings.Repeat("a", 32))))))
			w.Write(encryptedWithKey(metadata, u.metaKey))
		case "/res/win/152/" + strings.Repeat("a", 32) + "/ss_win.mani":
			fmt.Fprint(w, u.manifest)
		case "/v1/upstream-status":
			fmt.Fprint(w, `{"res_ver":"1234"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s.URL
}
func TestProbeSameRevisionCatalogUpdate(t *testing.T) {
	for _, tc := range []struct{ game, resource, diff string }{
		{"2.1.0", "1233", "9"},
		{"2.1.0", "1234", "8"},
		{"2.0.9", "1233", "9"},
	} {
		dir := game(t)
		put(t, dir, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:152\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:"+tc.game+"\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:"+tc.diff)
		put(t, dir, "Persistent_Store/ss_win.mani", "$RES_VER:"+tc.resource+"\n$GAME_VER:"+tc.game)
		up := upstream{}
		p := ProbeClient{UpstreamURL: up.server(t)}
		if result := p.ProbePatch(t.Context(), dir); result.Status != ProbeUpdate {
			t.Fatal(tc, result)
		}
	}
}

func TestProbe(t *testing.T) {
	d := game(t)
	for _, tc := range []struct {
		name string
		up   upstream
		want ProbeStatus
	}{{"match", upstream{}, ProbeMatch}, {"update", upstream{rev: 153}, ProbeUpdate}, {"older", upstream{rev: 151}, ProbeUnknown}, {"badMD5", upstream{badHash: true}, ProbeUnknown}, {"rule", upstream{activeRule: true}, ProbeUnknown}, {"offline", upstream{offline: true}, ProbeUnknown}} {
		t.Run(tc.name, func(t *testing.T) {
			p := ProbeClient{UpstreamURL: tc.up.server(t)}
			r := p.Probe(t.Context(), d)
			if r.Status != tc.want || r.Status == ProbeMatch && (r.Remote.ResVer != "1234" || r.Remote.DiffNo != "9") {
				t.Fatal(r)
			}
		})
	}
	u := upstream{}
	url := u.server(t)
	p := ProbeClient{UpstreamURL: url + "/bad", CloudURL: url}
	r := p.Probe(t.Context(), d)
	if r.Status != ProbeUnknown || r.Source != "cloud" || r.Remote.ResVer != "1234" {
		t.Fatal(r)
	}
	if _, e := decrypt(make([]byte, 17)); e == nil {
		t.Fatal("invalid ciphertext")
	}
	if _, e := message([]byte{10, 127, 0}); e == nil {
		t.Fatal("truncated protobuf")
	}
}

func TestCloudStatusFields(t *testing.T) {
	for _, diff := range []string{"null", "9", "\"9\""} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"res_ver":"123","server_revision":"152","diff_no":%s,"manifest_md5":"abc"}`, diff)
		}))
		r, err := (ProbeClient{}).FetchCloudUpstreamStatus(t.Context(), srv.URL)
		srv.Close()
		must(t, err)
		if r.ResVer != "123" || r.ServerRevision != 152 || r.ManifestMD5 != "abc" || diff != "null" && r.DiffNo != "9" || diff == "null" && r.DiffNo != "" {
			t.Fatal(r)
		}
	}
}

func TestProbeDirectMaintenance(t *testing.T) {
	for _, region := range []struct {
		name, notice string
		profile      Profile
		gameDir      func(*testing.T) string
	}{
		{"CN", "服务器维护中，预计结束时间： 2026-12-04 17:00:00", CNUncensorProfile(), cnGame},
		{"JP", "メンテナンス中です。終了予定は17:00です。", JPProfile(), game},
	} {
		t.Run(region.name, func(t *testing.T) {
			dir := region.gameDir(t)
			for _, tc := range []struct {
				name           string
				status         uint64
				notice         string
				stagedManifest bool
				want           ProbeStatus
				wantDetail     string
			}{
				{"staged manifest", 1, region.notice, true, ProbeMaintenance, "官方服务器维护中：" + region.notice},
				{"no manifest", 1, region.notice, false, ProbeMaintenance, "官方服务器维护中：" + region.notice},
				{"no notice", 1, "", false, ProbeMaintenance, "官方服务器维护中"},
				{"other status with notice", 2, region.notice, false, ProbeMaintenance, "官方服务器维护中：" + region.notice},
				{"unknown status", 2, "", false, ProbeUnknown, "服务器状态异常 (2)；云端缓存资源版本 1234"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					u := upstream{metaKey: region.profile.MetaAESKey, rev: 153, serverStatus: tc.status, serverMessage: " \t" + tc.notice + "\n ", offline: true, noManifest: !tc.stagedManifest}
					url := u.server(t)
					p := ProbeClient{UpstreamURL: url, CloudURL: url, ExpectedTag: region.profile.GameTag, MetaAESKey: region.profile.MetaAESKey}
					r := p.Probe(t.Context(), dir)
					if r.Status != tc.want || r.Detail != tc.wantDetail {
						t.Fatalf("probe: %+v", r)
					}
					if tc.want == ProbeUnknown {
						if r.Source != "cloud" {
							t.Fatalf("expected cloud fallback: %+v", r)
						}
						return
					}
					if r.Source != "direct" || r.Remote.ServerStatus != int(tc.status) || r.Remote.ServerMessage != tc.notice || r.Remote.ServerRevision != 153 {
						t.Fatalf("maintenance metadata: %+v", r)
					}
					if tc.stagedManifest {
						if r.Remote.ResVer != "1234" || r.Remote.DiffNo != "9" || r.Remote.ManifestMD5 != fmt.Sprintf("%x", md5.Sum([]byte(u.manifest))) {
							t.Fatalf("staged manifest: %+v", r.Remote)
						}
					} else if r.Remote.ResVer != "" || r.Remote.DiffNo != "" || r.Remote.ManifestMD5 != "" {
						t.Fatalf("unavailable manifest: %+v", r.Remote)
					}
				})
			}
		})
	}
}

func TestProbeCloudMaintenanceFallback(t *testing.T) {
	cases := []struct {
		name, response, resVer, notice, detail string
		serverStatus                           int
	}{
		{"null version", `{"status":"maintenance","server_status":1,"server_message":" 公式メンテナンス中 ","detail":"维护期间资源不可用","res_ver":null,"server_revision":null,"diff_no":null,"manifest_md5":null,"compatible_with_latest":false}`, "", "公式メンテナンス中", "官方服务器维护中：公式メンテナンス中", 1},
		{"staged version", `{"status":"maintenance","server_status":1,"server_message":null,"detail":"官方服务器维护中：预计 17:00 结束","res_ver":1234,"server_revision":153,"diff_no":9,"manifest_md5":"abc","compatible_with_latest":false}`, "1234", "", "官方服务器维护中：预计 17:00 结束", 1},
		{"missing version", `{"status":"maintenance","server_status":null,"detail":null}`, "", "", "官方服务器维护中", 0},
		{"empty version", `{"status":"maintenance","res_ver":""}`, "", "", "官方服务器维护中", 0},
	}
	for _, profile := range []Profile{CNUncensorProfile(), JPProfile()} {
		dirForRegion := game
		if profile.ID == CNUncensorProfile().ID {
			dirForRegion = cnGame
		}
		dir := dirForRegion(t)
		for _, tc := range cases {
			t.Run(profile.ID+"/"+tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/v1/upstream-status" {
						http.NotFound(w, r)
						return
					}
					fmt.Fprint(w, tc.response)
				}))
				defer srv.Close()
				p := ProbeClient{UpstreamURL: srv.URL, CloudURL: srv.URL, ExpectedTag: profile.GameTag, MetaAESKey: profile.MetaAESKey}
				r := p.Probe(t.Context(), dir)
				if r.Status != ProbeMaintenance || r.Source != "cloud" || r.Detail != tc.detail || r.Remote.Status != "maintenance" || r.Remote.ResVer != tc.resVer || r.Remote.ServerMessage != tc.notice || r.Remote.ServerStatus != tc.serverStatus {
					t.Fatalf("maintenance fallback: %+v", r)
				}
				if tc.resVer != "" && (r.Remote.ServerRevision != 153 || r.Remote.DiffNo != "9" || r.Remote.ManifestMD5 != "abc" || r.Remote.CompatibleWithLatest == nil || *r.Remote.CompatibleWithLatest) {
					t.Fatalf("staged cloud manifest: %+v", r.Remote)
				}
			})
		}
	}
}

func TestProbeCloudUnknownDetail(t *testing.T) {
	const detail = "上游资源清单暂不可用"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/upstream-status" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"status":"unknown","res_ver":null,"detail":%q}`, detail)
	}))
	defer srv.Close()
	p := ProbeClient{UpstreamURL: srv.URL, CloudURL: srv.URL}
	remote, err := p.FetchCloudUpstreamStatus(t.Context(), srv.URL)
	if remote.Detail != detail || err == nil || err.Error() != detail {
		t.Fatalf("cloud status: %+v, error: %v", remote, err)
	}
	r := p.Probe(t.Context(), game(t))
	if r.Status != ProbeUnknown || !strings.HasSuffix(r.Detail, "；云端查询失败 "+detail) {
		t.Fatalf("unknown fallback: %+v", r)
	}
}

func TestLiveCloudStatus(t *testing.T) {
	if os.Getenv("JPLOC_CHECK_LIVE") == "" {
		t.Skip("set JPLOC_CHECK_LIVE for live comparison")
	}
	b, err := fetch(t.Context(), nil, DefaultBaseURL+"/v1/upstream-status")
	must(t, err)
	var raw map[string]any
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	must(t, decoder.Decode(&raw))
	r, err := (ProbeClient{}).FetchCloudUpstreamStatus(t.Context(), DefaultBaseURL)
	must(t, err)
	for key, actual := range map[string]string{"res_ver": r.ResVer, "server_revision": fmt.Sprint(r.ServerRevision), "diff_no": r.DiffNo, "manifest_md5": r.ManifestMD5} {
		if actual == "" || actual != fmt.Sprint(raw[key]) {
			t.Fatalf("%s: got %q, endpoint %v", key, actual, raw[key])
		}
		t.Logf("%s=%s", key, actual)
	}
}
