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
	iv := bytes.Repeat([]byte{3}, 16)
	n := 16 - len(b)%16
	b = join(b, bytes.Repeat([]byte{byte(n)}, n))
	c, _ := aes.NewCipher([]byte("ZnUFA@S9%4KyoryM"))
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(b, b)
	return join(iv, b)
}

type upstream struct {
	rev                          uint64
	badHash, activeRule, offline bool
	manifest                     string
}

func (u *upstream) server(t *testing.T) string {
	t.Helper()
	if u.rev == 0 {
		u.rev = 152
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
			w.Write(encrypted(join(num(1, u.rev), val(2, num(3, online)), val(7, rule))))
		case "/meta/win.html":
			h := fmt.Sprintf("%x", md5.Sum([]byte(u.manifest)))
			if u.badHash {
				h = strings.Repeat("0", 32)
			}
			w.Write(encrypted(join(val(1, val(1, []byte("other"))), val(1, join(val(1, []byte("ss_win.mani")), val(2, []byte(h)), num(3, 152), val(4, []byte(strings.Repeat("a", 32))))))))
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
