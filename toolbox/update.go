// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/updatefeed"
)

const toolboxModule = "github.com/stellasora-cafe/noyabox"
const toolboxMirrorOrigin = updatefeed.Origin
const toolboxUpdateMirrorURL = toolboxMirrorOrigin + "/toolbox/latest.json"
const releaseRepo = "stellasora-cafe/NoyaBox"
const toolboxGitHubReleases = "https://api.github.com/repos/" + releaseRepo + "/releases"
const toolboxGitHubReleaseURL = toolboxGitHubReleases + "/latest"

// Release builds can set this with -ldflags "-X github.com/stellasora-cafe/noyabox/toolbox.buildVersion=v1.2.3".
var buildVersion string

var stableTag = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func currentToolboxVersion() string {
	if buildVersion != "" {
		return buildVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path == toolboxModule {
		return info.Main.Version
	}
	return ""
}

func checkToolboxUpdate(ctx context.Context, local string, client *http.Client, mirrorURL, githubURL string) (string, string) {
	for _, source := range []struct {
		url     string
		timeout time.Duration
	}{{mirrorURL, 5 * time.Second}, {githubURL, 30 * time.Second}} {
		if source.url == "" || ctx.Err() != nil {
			continue
		}
		requestCtx, cancel := context.WithTimeout(ctx, source.timeout)
		release, ok := fetchToolboxRelease(requestCtx, client, source.url)
		cancel()
		if !ok {
			continue
		}
		if source.url == toolboxUpdateMirrorURL {
			// The root tag belongs to the original 星塔工具箱 v2.x line.
			if release.NoyaBox == nil || release.NoyaBox.Verify(updatefeed.PublicKey()) != nil {
				continue
			}
			release = manualRelease(*release.NoyaBox)
		}
		if source.url == toolboxGitHubReleaseURL && !release.hasNoyaBoxAsset() {
			continue
		}
		if stableTag.MatchString(release.Tag) || source.url == githubURL {
			message, link := toolboxReleaseStatus(local, release.Tag)
			if link != "" && source.url == toolboxUpdateMirrorURL {
				link = release.mirrorDownload(installedToolbox)
			}
			return message, link
		}
	}
	return "工具箱：无法获取发布信息。", ""
}

func allowedToolboxUpdateURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	for _, blocked := range []string{"stella.ennead.cc", "share.fnnas.net", "hhmx.cn", "beichen24a1.github.io", "beichen_24.github.io"} {
		if host == blocked || strings.HasSuffix(host, "."+blocked) {
			return false
		}
	}
	for _, part := range strings.Split(strings.ToLower(u.Path), "/") {
		owner, _, _ := strings.Cut(strings.TrimPrefix(part, "@"), "@")
		if owner == "beichen24a1" || owner == "beichen_24" {
			return false
		}
	}
	return true
}

// Keep request attribution on the vetted release client. Both release
// metadata and callers sharing this client use the same fixed category.
type releaseHTTP struct{ client *http.Client }

func (c releaseHTTP) Do(req *http.Request) (*http.Response, error) {
	return evidence.Do(c.client, req, evidence.Update)
}
func toolboxUpdateHTTPClient(base *http.Client) releaseHTTP {
	if base == nil {
		base = httpClient
	}
	copied := *base
	prev := copied.CheckRedirect
	copied.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !allowedToolboxUpdateURL(req.URL) || len(via) > 5 {
			return errors.New("更新地址重定向无效")
		}
		if prev != nil {
			return prev(req, via)
		}
		return nil
	}
	return releaseHTTP{&copied}
}

type toolboxRelease struct {
	Tag          string              `json:"tag_name"`
	DownloadURL  string              `json:"download_url"`
	InstallerURL json.RawMessage     `json:"installer_url"`
	NoyaBox      *updatefeed.Release `json:"noyabox"`
	Assets       []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

func (r toolboxRelease) hasNoyaBoxAsset() bool {
	for _, asset := range r.Assets {
		if asset.Name == "NoyaBox-"+r.Tag+".exe" {
			return true
		}
	}
	return false
}

func manualRelease(r updatefeed.Release) toolboxRelease {
	installer, _ := json.Marshal(r.InstallerURL)
	return toolboxRelease{Tag: r.Tag, DownloadURL: r.DownloadURL, InstallerURL: installer}
}

func (r toolboxRelease) mirrorDownload(installed func() bool) string {
	// Only accept an exact, same-version package on the public mirror.
	const packages = toolboxMirrorOrigin + "/packages/"
	suffix := "-" + r.Tag + ".exe"
	// A malformed optional installer field must not break portable updates.
	var installer string
	if len(r.InstallerURL) != 0 && json.Unmarshal(r.InstallerURL, &installer) == nil &&
		installer == packages+"NoyaBox-Setup"+suffix && installed() {
		return installer
	}
	if r.DownloadURL == packages+"NoyaBox"+suffix || r.DownloadURL == packages+"noyabox"+suffix {
		return r.DownloadURL
	}
	// Tag-only manifests and clients through v2.3.1 use the original filename.
	return packages + "ss-cafe-tool" + suffix
}

func fetchToolboxRelease(ctx context.Context, client *http.Client, address string) (toolboxRelease, bool) {
	var release toolboxRelease
	if !fetchToolboxJSON(ctx, client, address, &release) {
		return toolboxRelease{}, false
	}
	return release, true
}

func fetchToolboxJSON(ctx context.Context, client *http.Client, address string, dst any) bool {
	return readToolboxJSON(ctx, client, address, dst) == nil
}
func readToolboxJSON(ctx context.Context, client *http.Client, address string, dst any) error {
	u, err := url.Parse(address)
	if err != nil {
		return evidence.Capture(err)
	}
	if !allowedToolboxUpdateURL(u) {
		return errors.New("更新地址无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return evidence.Capture(err)
	}
	res, err := toolboxUpdateHTTPClient(client).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return evidence.Status(errors.New("读取更新清单失败 "+strconv.Itoa(res.StatusCode)), res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil {
		return evidence.Capture(err)
	}
	if len(body) > 1<<20 {
		return evidence.Capture(errors.New("更新清单过大"))
	}
	return evidence.Capture(json.Unmarshal(body, dst))
}

func toolboxReleaseStatus(local, tag string) (string, string) {
	if !stableTag.MatchString(tag) {
		return "工具箱：发布版本号格式无效。", ""
	}
	page := "https://github.com/" + releaseRepo + "/releases/tag/" + url.PathEscape(tag)
	if !stableTag.MatchString(local) {
		return "工具箱：当前为开发构建，最新发布版本 " + tag, page
	}
	if newerVersion(strings.TrimPrefix(tag, "v"), strings.TrimPrefix(local, "v")) {
		return "工具箱：可从 " + local + " 更新至 " + tag, page
	}
	return "工具箱：当前 " + local + "，暂无更新。", ""
}

func newerVersion(candidate, current string) bool {
	if candidate == "" || current == "" {
		return false
	}
	a, b := strings.Split(candidate, "."), strings.Split(current, ".")
	order := 0
	for i := range max(len(a), len(b)) {
		x, y := 0, 0
		var err error
		if i < len(a) {
			x, err = strconv.Atoi(a[i])
			if err != nil || x < 0 {
				return false
			}
		}
		if i < len(b) {
			y, err = strconv.Atoi(b[i])
			if err != nil || y < 0 {
				return false
			}
		}
		if order == 0 {
			order = x - y
		}
	}
	return order > 0
}

// Only a normal CN update may leave manual asset patches in place. JP updates
// also repair partial localizations. Explicit repairs always check every file.
func (profile regionProfile) updateFiles(ctx context.Context, root *os.Root, previous, next manifest) ([]gameFile, error) {
	if profile.id != regionCN {
		return next.Files, ctx.Err()
	}
	old := make(map[string]gameFile, len(previous.Files))
	for _, f := range previous.Files {
		old[strings.ToLower(f.name())] = f
	}
	return uncheckedFiles(ctx, next.Files, nil, func(_ *fileVerifier, f gameFile) (bool, error) {
		key := strings.ToLower(f.name())
		last, exists := old[key]
		if !exists || last.Hash != f.Hash || last.Size != f.Size || !profile.patchAsset(key) {
			return false, nil
		}
		// Manual patches can change length and may not be in the catalog.
		info, err := root.Stat(filepath.FromSlash(f.name()))
		if os.IsNotExist(err) {
			return false, nil
		}
		return err == nil && info.Mode().IsRegular(), err
	})
}

func (profile regionProfile) patchAsset(key string) bool {
	switch filepath.Ext(key) {
	case ".exe", ".dll", ".sys":
		return false
	}
	return strings.HasPrefix(key, profile.dataPrefix+"/streamingassets/") ||
		(strings.HasPrefix(key, profile.dataPrefix+"/") && strings.HasSuffix(key, ".unity3d"))
}
