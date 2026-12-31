package jploc

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ProbeStatus string

const (
	twGameTag = "StellaSora_TW"

	ProbeMatch       ProbeStatus = "match"
	ProbeUpdate      ProbeStatus = "update"
	ProbeUnknown     ProbeStatus = "unknown"
	ProbeMaintenance ProbeStatus = "maintenance"
)

type LocalInfo struct {
	ResVer, GameVersion, ClientVersion, PrefsGameVersion, LauncherVersion, Tag, DiffNo string
	ServerRevision                                                                     int64
}
type RemoteInfo struct {
	ResVer                                          string `json:"res_ver"`
	GameVersion                                     string `json:"game_version"`
	ServerRevision                                  int64  `json:"server_revision"`
	ServerStatus                                    int    `json:"server_status,omitempty"`
	ServerMessage                                   string `json:"server_message,omitempty"`
	Detail                                          string `json:"detail,omitempty"`
	ClientVersion, DiffNo, ManifestURL, ManifestMD5 string
	LatestPatchResVer, Status, CheckedAt            string
	CompatibleWithLatest                            *bool
	effectiveMD5                                    string
}
type ProbeResult struct {
	Cause          error `json:"-"`
	Status         ProbeStatus
	Source, Detail string
	Local          LocalInfo
	Remote         RemoteInfo
}
type ProbeClient struct {
	UpstreamURL, CloudURL, MetaAESKey, ExpectedTag string
	HTTPClient                                     *http.Client
	bili                                           bool
}

func fields(b []byte) map[string]string {
	v := map[string]string{}
	for l := range strings.SplitSeq(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
		k, s, ok := strings.Cut(strings.TrimSuffix(l, "\r"), ":")
		if ok {
			v[k] = s
		}
	}
	return v
}
func localPrefs(dir string) (i LocalInfo, err error) {
	prefs, e := os.ReadFile(filepath.Join(dir, "prefs.dat"))
	if e != nil {
		return i, e
	}
	p := fields(prefs)
	i.ClientVersion = p["LOCAL_CLIENT_VERSION"]
	i.PrefsGameVersion = p["LOCAL_GAME_VERSION"]
	i.DiffNo = p["LOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION"]
	i.ServerRevision, e = strconv.ParseInt(p["LOCAL_SERVER_RESOURCE_VERSION"], 10, 64)
	if !digits.MatchString(p["LOCAL_SERVER_RESOURCE_VERSION"]) {
		return i, errors.New("invalid local server revision")
	}
	return i, e
}
func localInfo(dir string, bili bool) (LocalInfo, error) {
	i, e := localPrefs(dir)
	if e != nil {
		return i, e
	}
	b, e := os.ReadFile(filepath.Join(dir, "Persistent_Store", "ss_win.mani"))
	if e != nil {
		return i, e
	}
	m := fields(b)
	i.ResVer = m["$RES_VER"]
	i.GameVersion = m["$GAME_VER"]
	if bili {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return i, err
		}
		defer root.Close()
		v, err := BiliVersion(root)
		if err != nil {
			return i, err
		}
		// Bilibili adds a package revision to the three-part client version.
		i.LauncherVersion = strings.Join(strings.Split(v, ".")[:3], ".")
		i.Tag = "StellaSora_CN"
		return i, nil
	}
	b, e = os.ReadFile(filepath.Join(dir, "game-launcher-config.json"))
	if e != nil {
		return i, e
	}
	var cfg struct {
		Tag, Version string
		GameVersion  string `json:"game_version"`
	}
	if e = json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &cfg); e != nil {
		return i, e
	}
	i.Tag = cfg.Tag
	i.LauncherVersion = cfg.Version
	if i.LauncherVersion == "" {
		i.LauncherVersion = cfg.GameVersion
	}
	return i, nil
}
func decrypt(b []byte) ([]byte, error) { return (ProbeClient{}).decrypt(b) }
func (p ProbeClient) decrypt(b []byte) ([]byte, error) {
	if len(b) < 32 || len(b)%16 != 0 {
		return nil, errors.New("invalid encrypted metadata length")
	}
	key := p.MetaAESKey
	if key == "" {
		key = JPProfile().MetaAESKey
	}
	c, err := aes.NewCipher([]byte(key))
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(b)-16)
	cipher.NewCBCDecrypter(c, b[:16]).CryptBlocks(out, b[16:])
	n := int(out[len(out)-1])
	if n < 1 || n > 16 || !bytes.Equal(out[len(out)-n:], bytes.Repeat([]byte{byte(n)}, n)) {
		return nil, errors.New("invalid metadata padding")
	}
	return out[:len(out)-n], nil
}

type field struct {
	id, number uint64
	data       []byte
}

func walk(b []byte, visit func(field) error) error {
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 || tag>>3 == 0 {
			return errors.New("invalid protobuf tag")
		}
		b = b[n:]
		x := field{id: tag >> 3}
		v, n := binary.Uvarint(b)
		if n <= 0 {
			return io.ErrUnexpectedEOF
		}
		b = b[n:]
		switch tag & 7 {
		case 0:
			x.number = v
		case 2:
			if v > uint64(len(b)) {
				return io.ErrUnexpectedEOF
			}
			x.data = b[:v]
			b = b[v:]
		default:
			return errors.New("unsupported protobuf field")
		}
		if e := visit(x); e != nil {
			return e
		}
	}
	return nil
}
func message(b []byte) (map[uint64]field, error) {
	v := map[uint64]field{}
	e := walk(b, func(f field) error { v[f.id] = f; return nil })
	return v, e
}
func version(s string) ([4]int, error) {
	v := [4]int{-1, -1, -1, -1}
	a := strings.Split(s, ".")
	if len(a) < 2 || len(a) > 4 {
		return v, fmt.Errorf("invalid version %q", s)
	}
	for i, n := range a {
		x, e := strconv.Atoi(n)
		if e != nil || x < 0 {
			return v, fmt.Errorf("invalid version %q", s)
		}
		v[i] = x
	}
	return v, nil
}
func (p ProbeClient) checkRule(m map[uint64]field, client string) error {
	channel := "Official"
	if p.bili {
		channel = "Bilibili"
	}
	if m[7].number == 0 || (m[1].number != 0 && m[1].number != 3) || (len(m[2].data) > 0 && !strings.EqualFold(string(m[2].data), channel) && string(m[2].data) != "ALL") {
		return nil
	}
	a, e := version(client)
	if e != nil {
		return e
	}
	b, e := version(string(m[3].data))
	if e != nil {
		return e
	}
	cmp := 0
	for i := range a {
		if a[i] != b[i] {
			cmp = a[i] - b[i]
			break
		}
	}
	matched := []bool{cmp == 0, cmp < 0, cmp > 0, cmp <= 0, cmp >= 0}
	op := m[4].number
	if op >= uint64(len(matched)) || matched[op] {
		return errors.New("客户端版本需要更新，请在设置中检查游戏更新")
	}
	return nil
}
func fetch(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	client := *c
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return fetchMetadata(ctx, &client, url)
}
func fetchMetadata(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Cache-Control", "no-cache")
	r, e := evidence.Do(client, req, evidence.Patches)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", url, r.Status)
	}
	const limit = 128 << 20
	b, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if len(b) > limit {
		return nil, errors.New("metadata too large")
	}
	return b, e
}
func FetchCloudUpstreamStatus(ctx context.Context, baseURL string) (r RemoteInfo, err error) {
	return (ProbeClient{}).FetchCloudUpstreamStatus(ctx, baseURL)
}
func (p ProbeClient) FetchCloudUpstreamStatus(ctx context.Context, baseURL string) (r RemoteInfo, err error) {
	if baseURL == "" {
		baseURL = p.CloudURL
	}
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	b, e := fetch(ctx, p.HTTPClient, strings.TrimRight(baseURL, "/")+"/v1/upstream-status")
	if e != nil {
		return r, e
	}
	var wire struct {
		ResVer               json.RawMessage `json:"res_ver"`
		ServerRevision       json.Number     `json:"server_revision"`
		DiffNo               json.Number     `json:"diff_no"`
		ManifestMD5          string          `json:"manifest_md5"`
		LatestPatchResVer    json.Number     `json:"latest_patch_res_ver"`
		CompatibleWithLatest *bool           `json:"compatible_with_latest"`
		Status               string          `json:"status"`
		ServerStatus         int             `json:"server_status"`
		ServerMessage        string          `json:"server_message"`
		Detail               string          `json:"detail"`
		CheckedAt            string          `json:"checked_at"`
	}
	e = json.Unmarshal(b, &wire)
	if e == nil && len(wire.ResVer) != 0 {
		if wire.ResVer[0] == '"' {
			e = json.Unmarshal(wire.ResVer, &r.ResVer)
		} else {
			var resVer json.Number
			e = json.Unmarshal(wire.ResVer, &resVer)
			r.ResVer = resVer.String()
		}
	}
	if e == nil && wire.ServerRevision != "" {
		r.ServerRevision, e = wire.ServerRevision.Int64()
	}
	r.DiffNo, r.ManifestMD5 = wire.DiffNo.String(), wire.ManifestMD5
	r.LatestPatchResVer, r.CompatibleWithLatest, r.Status, r.CheckedAt = wire.LatestPatchResVer.String(), wire.CompatibleWithLatest, wire.Status, wire.CheckedAt
	r.ServerStatus, r.ServerMessage, r.Detail = wire.ServerStatus, strings.TrimSpace(wire.ServerMessage), strings.TrimSpace(wire.Detail)
	if e == nil && r.Status != string(ProbeMaintenance) && !digits.MatchString(r.ResVer) {
		if r.Detail != "" {
			e = errors.New(r.Detail)
		} else {
			e = errors.New("missing upstream res_ver")
		}
	}
	return r, e
}

func maintenanceDetail(message string) string {
	const summary = "官方服务器维护中"
	if message == "" {
		return summary
	}
	return summary + "：" + message
}

func (p ProbeClient) Probe(ctx context.Context, dir string) ProbeResult {
	return p.probe(ctx, dir, false)
}

// ProbePatch also resolves the target game and client for preloading.
func (p ProbeClient) ProbePatch(ctx context.Context, dir string) ProbeResult {
	return p.probe(ctx, dir, true)
}

func (p ProbeClient) probe(ctx context.Context, dir string, resolveUpdateVersion bool) ProbeResult {
	r := ProbeResult{Status: ProbeUnknown, Source: "direct"}
	if p.ExpectedTag == twGameTag {
		// Never use the legacy JP defaults or a patch mirror for Taiwan.
		if strings.TrimRight(p.UpstreamURL, "/") == "" || len(p.MetaAESKey) != 16 || p.bili {
			r.Detail = "缺少台服官方资源配置"
			return r
		}
		p.CloudURL = ""
	}
	var e error
	r.Local, e = localPrefs(dir)
	if e == nil {
		e = p.direct(ctx, dir, &r, resolveUpdateVersion)
	}
	if e == nil {
		return r
	}
	r.Cause = evidence.Capture(e)
	r.Detail = e.Error()
	if p.CloudURL != "" && ctx.Err() == nil {
		c, err := p.FetchCloudUpstreamStatus(ctx, p.CloudURL)
		if err == nil {
			r.Source = "cloud"
			r.Remote = c
			if c.Status == string(ProbeMaintenance) {
				r.Status = ProbeMaintenance
				r.Detail = maintenanceDetail(c.ServerMessage)
				if c.ServerMessage == "" && c.Detail != "" {
					r.Detail = c.Detail
				}
			} else {
				r.Detail += "；云端缓存资源版本 " + c.ResVer
			}
		} else {
			r.Cause = errors.Join(r.Cause, evidence.Capture(err))
			r.Detail += "；云端查询失败 " + err.Error()
		}
	}
	return r
}
func (p ProbeClient) direct(ctx context.Context, dir string, r *ProbeResult, resolveUpdateVersion bool) error {
	root := strings.TrimRight(p.UpstreamURL, "/")
	if root == "" {
		root = JPProfile().UpstreamURL
	}
	meta := func(name string) ([]byte, error) {
		b, e := fetch(ctx, p.HTTPClient, root+"/meta/"+name+".html")
		if e != nil {
			return nil, e
		}
		return p.decrypt(b)
	}
	b, e := meta("serverlist")
	if e != nil {
		return e
	}
	online := false
	var serverStatus uint64
	var serverMessage string
	if _, e = version(r.Local.ClientVersion); e != nil {
		return e
	}
	e = walk(b, func(f field) error {
		switch f.id {
		case 1:
			r.Remote.ServerRevision = int64(f.number)
		case 3:
			serverStatus = f.number
		case 4:
			serverMessage = strings.TrimSpace(string(f.data))
		case 2, 7:
			m, e := message(f.data)
			if e != nil {
				return e
			}
			if f.id == 7 {
				for id := range m {
					if id > 7 {
						return errors.New("unknown rule field")
					}
				}
				return p.checkRule(m, r.Local.ClientVersion)
			}
			for id := range m {
				if id > 4 {
					return errors.New("unknown agent field")
				}
			}
			online = online || m[3].number == 1
		case 6:
		default:
			return errors.New("unknown ServerListMeta field")
		}
		return nil
	})
	if e != nil {
		return e
	}
	r.Remote.ServerStatus, r.Remote.ServerMessage = int(serverStatus), serverMessage
	if serverStatus != 0 {
		if serverStatus != 1 && serverMessage == "" {
			return fmt.Errorf("服务器状态异常 (%d)", serverStatus)
		}
		r.Status = ProbeMaintenance
		r.Detail = maintenanceDetail(serverMessage)
		if r.Remote.ServerRevision > 0 {
			remote := r.Remote
			if _, err := p.readRemoteManifest(ctx, root, &remote); err == nil {
				r.Remote = remote
			}
		}
		return nil
	}
	rev := r.Remote.ServerRevision
	l := r.Local
	if !online || rev <= 0 || rev < l.ServerRevision {
		return errors.New("服务器状态或修订号异常")
	}
	if rev > l.ServerRevision {
		r.Status = ProbeUpdate
		r.Detail = regionName(p.ExpectedTag) + "有资源更新"
		if resolveUpdateVersion {
			remote := r.Remote
			if _, err := p.readRemoteManifest(ctx, root, &remote); err == nil {
				r.Remote = remote
			}
		}
		return nil
	}
	r.Local, e = localInfo(dir, p.bili)
	if e != nil {
		return e
	}
	l = r.Local
	if l.ServerRevision != rev {
		return errors.New("查询期间本地资源版本已变化")
	}
	compMode, e := p.readRemoteManifest(ctx, root, &r.Remote)
	if e != nil {
		return e
	}
	tag := p.ExpectedTag
	if tag == "" {
		tag = JPProfile().GameTag
	}
	t := r.Remote
	sameClient := compMode == "TARGET" && l.Tag == tag && l.ClientVersion == t.ClientVersion &&
		l.LauncherVersion == t.ClientVersion && l.GameVersion == l.PrefsGameVersion
	sameBuild := sameClient && l.GameVersion == t.GameVersion
	if sameBuild || sameClient && gameVersionAdvanced(l.GameVersion, t.GameVersion) {
		// A CDN rollout can expose a newer effective catalog before the
		// server-list revision changes. Never treat a rollback as current.
		if resourceAdvanced(l.ResVer, t.ResVer) || (sameBuild && l.ResVer == t.ResVer && resourceAdvanced(l.DiffNo, t.DiffNo)) {
			r.Status, r.Detail = ProbeUpdate, regionName(tag)+"有资源更新"
			return nil
		}
	}
	if !sameBuild || l.ResVer != t.ResVer || l.DiffNo != t.DiffNo {
		return errors.New(regionName(tag) + "本地与远端资源字段不一致")
	}
	if tag == twGameTag {
		raw, err := os.ReadFile(filepath.Join(dir, "Persistent_Store", "ss_win.mani"))
		if err != nil {
			return err
		}
		if _, err = matchAdaptiveCatalog(raw, t.effectiveMD5, l); err != nil {
			return err
		}
	}
	r.Status = ProbeMatch
	r.Detail = regionName(tag) + "客户端与在线资源匹配"
	return nil
}

func gameVersionAdvanced(local, remote string) bool {
	a, e := version(local)
	b, err := version(remote)
	return e == nil && err == nil && slices.Compare(a[:], b[:]) < 0
}

func resourceAdvanced(local, remote string) bool {
	a, err := strconv.ParseUint(local, 10, 64)
	b, remoteErr := strconv.ParseUint(remote, 10, 64)
	return err == nil && remoteErr == nil && b > a
}

func (p ProbeClient) readRemoteManifest(ctx context.Context, root string, t *RemoteInfo) (string, error) {
	b, e := fetch(ctx, p.HTTPClient, root+"/meta/win.html")
	if e != nil {
		return "", e
	}
	b, e = p.decrypt(b)
	if e != nil {
		return "", e
	}
	var entry map[uint64]field
	// Keep the effective catalog checksum from this same win.html snapshot.
	diffs := make(map[string]string)
	e = walk(b, func(f field) error {
		if f.id != 1 {
			return errors.New("invalid ClientDiff")
		}
		m, e := message(f.data)
		name := string(m[1].data)
		if name == "ss_win.mani" {
			if entry != nil {
				return errors.New("duplicate ss_win.mani entry")
			}
			entry = m
		} else if p.ExpectedTag == twGameTag && strings.HasPrefix(name, "p_") && strings.HasSuffix(name, "_m.ss_win.mani") {
			if _, exists := diffs[name]; exists || m[3].number == 0 || m[3].number > uint64(t.ServerRevision) {
				return errors.New("台服差分清单索引异常")
			}
			diffs[name] = string(m[2].data)
		}
		return e
	})
	if e != nil {
		return "", e
	}
	path := string(entry[4].data)
	raw, e := hex.DecodeString(path)
	v := entry[3].number
	if e != nil || len(raw) != 16 || v == 0 || v > uint64(t.ServerRevision) {
		return "", errors.New("invalid ss_win.mani entry")
	}
	t.ManifestURL = fmt.Sprintf("%s/res/win/%d/%s/ss_win.mani", root, v, path)
	b, e = fetch(ctx, p.HTTPClient, t.ManifestURL)
	if e != nil {
		return "", e
	}
	t.ManifestMD5 = fmt.Sprintf("%x", md5.Sum(b))
	if !strings.EqualFold(t.ManifestMD5, string(entry[2].data)) {
		return "", errors.New("远端资源清单 MD5 不符")
	}
	m := fields(b)
	t.ResVer = m["$RES_VER"]
	t.GameVersion = m["$GAME_VER"]
	t.ClientVersion = m["$CLIENT_VER"]
	t.DiffNo = m["$BIN_DIFF_PATCH_VER"]
	if _, present := m["$BIN_DIFF_PATCH_VER"]; !present {
		t.DiffNo = "0"
	}
	if !digits.MatchString(t.ResVer) || !digits.MatchString(t.DiffNo) {
		return "", errors.New("资源版本字段无效")
	}
	t.effectiveMD5 = t.ManifestMD5
	if t.DiffNo != "0" {
		matches := regexp.MustCompile("(?m)^\\$BIN_DIFF_PATCH_INFO:"+t.DiffNo+"\\|([0-9]+)\\|").FindAllSubmatch(b, 2)
		if len(matches) != 1 {
			return "", errors.New("缺少有效差分版本")
		}
		t.ResVer = string(matches[0][1])
		t.effectiveMD5 = diffs["p_"+t.DiffNo+"_m.ss_win.mani"]
	}
	if _, e := version(t.GameVersion); e != nil {
		return "", e
	}
	if _, e := version(t.ClientVersion); e != nil {
		return "", e
	}
	return m["$CLIENT_VER_COMP_MODE"], nil
}
