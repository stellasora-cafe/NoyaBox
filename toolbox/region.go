// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"net/url"
	"slices"
	"strings"
	"time"
)

type launcherRegion string

const (
	regionCN   launcherRegion = "cn"
	regionJP   launcherRegion = "jp"
	regionBili launcherRegion = "bili"
	regionTW   launcherRegion = "tw"
	regionEN   launcherRegion = "intl"
	regionKR   launcherRegion = "kr"
)

var launcherRegions = [...]launcherRegion{regionCN, regionBili, regionTW, regionJP, regionEN, regionKR}

// ValidRegion reports whether a launcher ID identifies a distinct client.
func ValidRegion(id string) bool             { return launcherRegion(id).valid() }
func (r launcherRegion) valid() bool         { return slices.Contains(launcherRegions[:], r) }
func (r launcherRegion) isCN() bool          { return r == regionCN || r == regionBili }
func (r launcherRegion) supportsPatch() bool { return r.isCN() || r == regionJP }

type regionProfile struct {
	id                                           launcherRegion
	label, tag, gameName, executable, dataPrefix string
	api, version, salt, site, registry, pathFile string
	images, pages                                []string
	zone                                         *time.Location
}

var cnProfile = regionProfile{
	id: regionCN, label: "国服", tag: "StellaSora_CN", gameName: "xtlr", executable: "xtlr.exe", dataPrefix: "xtlr_data",
	api: "https://launcher-api.yostar.net", version: "1.3.0", salt: "872550AD59A235662C5B7D5F88CEBE4B", site: "https://stellasora.yostar.cn/",
	registry: `Software\RoamingStar\xtlr`, pathFile: "stella-install-path",
	images: []string{"game-launcher-ss-cn.yostar.net", "game-launcher-ss-cn-bk.yostar.net"}, pages: []string{"stellasora.yostar.cn"}, zone: time.FixedZone("Asia/Shanghai", 8*3600),
}

const jpPackageHost = "launcher-pkg-ss-jp.yo-star.com"
const jpBackupHost = "launcher-pkg-ss-jp-bk.yo-star.com"

var jpProfile = regionProfile{
	id: regionJP, label: "日服", tag: "StellaSora_JP", gameName: "StellaSora", executable: "StellaSora.exe", dataPrefix: "stellasora_data",
	api: "https://api-launcher-jp.yo-star.com", version: "1.6.0", salt: "DE7108E9B2842FD460F4777702727869", site: "https://stellasora.jp/",
	registry: `Software\Yostar, Inc.\StellaSora`, pathFile: "stella-install-path-jp",
	images: []string{jpPackageHost, jpBackupHost, "webusstatic.yo-star.com"}, pages: []string{"stellasora.jp", "x.com", "www.youtube.com", "account.yostar.co.jp", "webusstatic.yo-star.com"}, zone: time.FixedZone("Asia/Tokyo", 9*3600),
}

var biliProfile = regionProfile{
	id: regionBili, label: "B服", tag: "StellaSora Game", gameName: "xtlr", executable: "xtlr.exe", dataPrefix: "xtlr_data",
	api: "https://wpg-api.biligame.com", site: "https://www.biligame.com/detail/?id=111603", pathFile: "stella-install-path-bili",
	images: cnProfile.images, pages: cnProfile.pages, zone: cnProfile.zone,
}

var twProfile = regionProfile{
	id: regionTW, label: "台服", tag: "StellaSora_TW", gameName: "StellaSora", executable: "StellaSora.exe", dataPrefix: "stellasora_data",
	api: "https://api-launcher-tw.stargazer-games.com", version: "1.8.2", salt: jpProfile.salt, site: "https://stellasora.stargazer-games.com/",
	registry: `Software\Stargazer HongKong Limited\StellaSora`, pathFile: "stella-install-path-tw",
	images: []string{"launcher-pkg-ss-hk.stargazer-games.com", "launcher-pkg-ss-hk-bk.stargazer-games.com", "webusstatic.yo-star.com"}, pages: []string{"stellasora.stargazer-games.com", "discord.gg", "www.facebook.com", "www.youtube.com", "webusstatic.yo-star.com", "www.e-play.com.tw", "docs.google.com"}, zone: time.FixedZone("Asia/Taipei", 8*3600),
}

// The EN and KR clients share a Windows settings key. Never clear it when
// removing just one of the two installations.
var enProfile = regionProfile{
	id: regionEN, label: "国际服", tag: "StellaSora_EN", gameName: "StellaSora", executable: "StellaSora.exe", dataPrefix: "stellasora_data",
	api: "https://api-launcher-en.yo-star.com", version: "1.6.0", salt: jpProfile.salt, site: "https://stellasora.global/",
	pathFile: "stella-install-path-intl",
	images:   []string{"launcher-pkg-ss-en.yo-star.com", "launcher-pkg-ss-en-bk.yo-star.com", "webusstatic.yo-star.com"}, pages: []string{"stellasora.global", "discord.com", "www.facebook.com", "www.youtube.com", "x.com", "webusstatic.yo-star.com"}, zone: time.UTC,
}

var krProfile = regionProfile{
	id: regionKR, label: "韩服", tag: "StellaSora_KR", gameName: "StellaSora", executable: "StellaSora.exe", dataPrefix: "stellasora_data",
	api: "https://api-launcher-kr.yo-star.com", version: "1.6.0", salt: jpProfile.salt, site: "https://stellasora.kr/",
	pathFile: "stella-install-path-kr",
	images:   []string{"launcher-pkg-ss-kr.yo-star.com", "launcher-pkg-ss-kr-bk.yo-star.com", "webusstatic.yo-star.com"}, pages: []string{"stellasora.kr", "account.yostar.kr", "game.naver.com", "www.youtube.com", "x.com", "webusstatic.yo-star.com", "payment.yostar.kr"}, zone: time.FixedZone("Asia/Seoul", 9*3600),
}

func (r launcherRegion) profile() regionProfile {
	switch r {
	case regionCN:
		return cnProfile
	case regionJP:
		return jpProfile
	case regionBili:
		return biliProfile
	case regionTW:
		return twProfile
	case regionEN:
		return enProfile
	case regionKR:
		return krProfile
	}
	return regionProfile{}
}

func (profile regionProfile) otherInstallTag(name string) bool {
	for _, id := range launcherRegions {
		if id != profile.id && strings.EqualFold(name, id.profile().tag) {
			return true
		}
	}
	return false
}

func allowedURL(raw string, hosts []string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && slices.Contains(hosts, u.Host)
}
