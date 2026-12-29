// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const biliPackagePath = "games/PcGames/11731/"

var biliCDNs = []string{"https://pkg.biligame.com", "https://pkgdl.biligame.net"}
var biliPackageID = regexp.MustCompile("^[0-9_.-]+$")

// The Bilibili PC service exposes individual files alongside the compressed
// package. Use the repair tree even on first install so resumes need no archive.
func (profile regionProfile) biliGame(ctx context.Context) (gameVersion, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, profile.api+"/api/pcg/config/pkgVerCheck/v2", strings.NewReader("game_id=11731"))
	if err != nil {
		return gameVersion{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := evidence.Do(httpClient, req, evidence.Startup)
	if err != nil {
		return gameVersion{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return gameVersion{}, fmt.Errorf("B服版本服务 HTTP %d", res.StatusCode)
	}
	var reply struct {
		Code *int
		Data struct {
			Version string `json:"game_version"`
			Package struct {
				Exe string `json:"game_exe"`
			} `json:"game_package"`
			Repair struct {
				Base   string `json:"game_file_url"`
				Config string `json:"config_url"`
			} `json:"game_repair_config"`
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply); err != nil {
		return gameVersion{}, err
	}
	d := reply.Data
	if reply.Code == nil || *reply.Code != 0 || d.Package.Exe != profile.executable || !newerVersion(d.Version, "0") {
		return gameVersion{}, errors.New("B服版本或程序信息无效")
	}
	base := strings.TrimSuffix(d.Repair.Base, "/")
	u, err := url.Parse(base)
	if err != nil || !allowedURL(base, []string{"pkg.biligame.com", "pkgdl.biligame.net"}) || d.Repair.Config != base+"/version_files.json" || !validBiliBasis(d.Version, strings.TrimPrefix(u.Path, "/")) {
		return gameVersion{}, errors.New("B服下载目录无效")
	}
	return gameVersion{Version: d.Version, Exe: profile.gameName, Basis: strings.TrimPrefix(u.Path, "/")}, nil
}

func validBiliBasis(version, basis string) bool {
	id, ok := strings.CutPrefix(basis, biliPackagePath+version+"/11731_")
	return ok && newerVersion(version, "0") && strings.HasPrefix(id, version+"_") && biliPackageID.MatchString(id)
}

func (profile regionProfile) biliManifest(ctx context.Context, version, basis string) (manifest, string, error) {
	// Imported copies have channel and version metadata but no NoyaBox manifest.
	if basis == "" {
		game, err := profile.biliGame(ctx)
		if err != nil {
			return manifest{}, "", err
		}
		if game.Version != version {
			return manifest{}, "", errors.New("B服基础包版本已变化，请先更新游戏")
		}
		basis = game.Basis
	}
	if !validBiliBasis(version, basis) {
		return manifest{}, "", errors.New("B服清单路径无效")
	}
	var last error
	for _, cdn := range biliCDNs {
		var catalog struct {
			Version string `json:"game_version"`
			Files   []struct {
				File, MD5 string
				Size      int64
			} `json:"version_files"`
		}
		if err := getJSON(ctx, cdn+"/"+basis+"/version_files.json", "", &catalog); err != nil {
			if ctx.Err() != nil {
				return manifest{}, "", ctx.Err()
			}
			last = err
			continue
		}
		if catalog.Version != version {
			last = errors.New("B服文件清单版本不匹配")
			continue
		}
		m := manifest{Name: profile.tag, Version: version, Basis: basis}
		for _, f := range catalog.Files {
			m.Files = append(m.Files, gameFile{Path: f.File, Hash: strings.ToLower(f.MD5), Size: f.Size})
		}
		if err := m.validate(profile); err != nil {
			last = err
			continue
		}
		return m, basis, nil
	}
	return manifest{}, "", last
}
