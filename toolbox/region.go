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
	regionCN launcherRegion = "cn"
	regionJP launcherRegion = "jp"
)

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

func (r launcherRegion) profile() regionProfile {
	if r == regionJP {
		return jpProfile
	}
	return cnProfile
}

func (profile regionProfile) otherInstallTag(name string) bool {
	return (profile.id != regionCN && strings.EqualFold(name, cnProfile.tag)) ||
		(profile.id != regionJP && strings.EqualFold(name, jpProfile.tag))
}

func allowedURL(raw string, hosts []string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && slices.Contains(hosts, u.Host)
}
