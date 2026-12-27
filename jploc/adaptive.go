package jploc

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// AdaptiveSnapshot is obtained exclusively from the game's official endpoints
// and the installed resource catalog. It does not depend on a Cafe manifest.
type AdaptiveSnapshot struct {
	Local         LocalInfo
	LocalSHA256   string
	CatalogSHA256 string
	Maintenance   bool
}

// StoppedGame validates the directory without ever starting a client.
func (profile Profile) StoppedGame(dir string) (string, error) {
	root, err := profile.gameRoot(dir)
	if err != nil {
		return "", err
	}
	if err = checkStoppedFor(root, profile.Executable); err != nil {
		return "", err
	}
	return root, nil
}

// The game copies the effective p_N_m catalog and adds the patch index.
func normalizedCatalog(data []byte, local LocalInfo) ([]byte, error) {
	// A first release can have no p_N_m yet. Pin the full official file,
	// including its optional zero marker, instead of stripping an index.
	if local.DiffNo == "0" {
		if v := fields(data)["$BIN_DIFF_PATCH_VER"]; v != "" && v != "0" {
			return nil, errors.New("本地差分版本不一致")
		}
		return data, nil
	}
	clean := bytes.NewBuffer(make([]byte, 0, len(data)))
	indexed := make(map[string]string)
	version := ""
	for line := range bytes.SplitAfterSeq(data, []byte{'\n'}) {
		s := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		if v, ok := strings.CutPrefix(s, "$BIN_DIFF_PATCH_VER:"); ok {
			if version != "" || v != local.DiffNo {
				return nil, errors.New("本地差分版本不一致")
			}
			version = v
			continue
		}
		if v, ok := strings.CutPrefix(s, "$BIN_DIFF_PATCH_INFO:"); ok {
			p := strings.Split(v, "|")
			if len(p) < 2 || !digits.MatchString(p[0]) || !digits.MatchString(p[1]) || indexed[p[0]] != "" {
				return nil, errors.New("本地差分索引无效")
			}
			indexed[p[0]] = p[1]
			continue
		}
		clean.Write(line)
	}
	if version == "" || indexed[version] != local.ResVer {
		return nil, errors.New("请先在游戏内完成资源更新和校验，再退出游戏")
	}
	return clean.Bytes(), nil
}

func matchAdaptiveCatalog(data []byte, expected string, local LocalInfo) (string, error) {
	body, err := normalizedCatalog(data, local)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(fmt.Sprintf("%x", md5.Sum(body)), expected) {
		return "", errors.New("本地资源清单与官方有效差分不一致，请完成游戏内更新与校验")
	}
	hdr := fields(body)
	if hdr["$CLIENT_VER"] != local.ClientVersion || hdr["$CLIENT_VER_COMP_MODE"] != "TARGET" || hdr["$GAME_VER"] != local.GameVersion || hdr["$RES_VER"] != local.ResVer {
		return "", errors.New("资源清单的游戏或客户端版本不匹配")
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// CheckAdaptiveCatalog accepts a current maintenance catalog for preflight.
// The caller decides when a preflight may advance to an installation.
func (profile Profile) CheckAdaptiveCatalog(ctx context.Context, dir string) (AdaptiveSnapshot, error) {
	var out AdaptiveSnapshot
	root, err := profile.StoppedGame(dir)
	if err != nil {
		return out, err
	}
	for _, p := range profile.metadataFiles(root) {
		if _, err = unlinkedPath(root, p); err != nil {
			return out, err
		}
	}
	l, err := localInfo(root, profile.bili)
	if err != nil {
		return out, err
	}
	if l.Tag != profile.GameTag || l.ClientVersion != l.LauncherVersion || l.PrefsGameVersion != l.GameVersion ||
		!digits.MatchString(l.ResVer) || !digits.MatchString(l.DiffNo) || l.ServerRevision <= 0 {
		return out, errors.New("区服或本地版本不匹配，请完成游戏内更新并退出")
	}
	probe := ProbeClient{UpstreamURL: profile.UpstreamURL, ExpectedTag: profile.GameTag, MetaAESKey: profile.MetaAESKey, bili: profile.bili}
	p := probe.Probe(ctx, root)
	if p.Source != "direct" || (p.Status != ProbeMaintenance && p.Status != ProbeMatch) {
		return out, fmt.Errorf("尚未确认官方当前版本（%s）。请检查网络，完成游戏内更新后重试", p.Detail)
	}
	if l.ResVer != p.Remote.ResVer || l.DiffNo != p.Remote.DiffNo || l.ServerRevision != p.Remote.ServerRevision {
		return out, errors.New("当前资源未更新至官方版本，请在游戏内完成更新并退出")
	}
	if d, e := strconv.Atoi(l.DiffNo); e != nil || d < 0 || d > 100000 || strconv.Itoa(d) != l.DiffNo {
		return out, errors.New("无效的差分编号")
	}
	index, err := probe.resourceIndex(ctx)
	if err != nil {
		return out, fmt.Errorf("无法核实官方差分索引 %w", err)
	}
	entries := index["p_"+l.DiffNo+"_m.ss_win.mani"]
	if l.DiffNo == "0" {
		entries = index["ss_win.mani"]
	}
	if len(entries) != 1 || len(index["ss_win.mani"]) != 1 || !strings.EqualFold(index["ss_win.mani"][0].hash, p.Remote.ManifestMD5) {
		return out, errors.New("官方资源索引正在变化，请稍后重试")
	}
	raw, err := os.ReadFile(filepath.Join(root, "Persistent_Store", "ss_win.mani"))
	if err != nil {
		return out, err
	}
	h, err := matchAdaptiveCatalog(raw, entries[0].hash, l)
	if err != nil {
		return out, err
	}
	again, err := localInfo(root, profile.bili)
	if err != nil || l != again {
		return out, errors.New("检测期间游戏资源发生变化")
	}
	body, err := normalizedCatalog(raw, l)
	if err != nil {
		return out, err
	}
	return AdaptiveSnapshot{Local: l, LocalSHA256: h, CatalogSHA256: fmt.Sprintf("%x", sha256.Sum256(body)), Maintenance: p.Status == ProbeMaintenance}, nil
}
