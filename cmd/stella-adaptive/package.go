// Command stella-adaptive installs a pinned pre-release onto the current
// official resources. It cannot fetch patch payloads or launch the game.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/stellasora-cafe/noyabox/jploc"
)

// Populated from the actual package bytes by the release build.
var region, resourcesHash, runtimeHash string

type plan struct {
	Schema   int
	Region   string
	Client   string
	Game     string `json:"game_version"`
	Res      string `json:"res_ver"`
	Diff     int    `json:"diff_no"`
	Revision int64
	Catalog  string `json:"catalog_sha256"`
	Files    []jploc.File
}

func readPlan(z *zip.Reader, p jploc.Profile) (plan, error) {
	// A major release may start with the full catalog and no diff yet.
	// Missing and null diff_no fields must not count as explicit zero.
	a := plan{Diff: -1}
	f, err := z.Open("plan.json")
	if err != nil {
		return a, err
	}
	defer f.Close()
	if err = json.NewDecoder(io.LimitReader(f, 64<<20)).Decode(&a); err != nil {
		return a, err
	}
	if a.Schema != 1 || a.Region != region || a.Diff < 0 || a.Diff > 100000 || a.Revision < 1 || len(a.Files) == 0 || len(a.Catalog) != 64 || a.Client == "" || a.Game == "" || a.Res == "" {
		return a, errors.New("预发计划不完整或区服错误")
	}
	seen := map[string]bool{}
	for _, f := range a.Files {
		key := strings.ToLower(f.Path)
		if err = p.ValidateRelativeTargetPath(f.Path); err != nil {
			return a, err
		}
		if seen[key] || p.ModuleFor(f.Layer) == "" || len(f.OriginalSHA256) != 64 || len(f.PatchedSHA256) != 64 || f.PatchedSize < 1 {
			return a, fmt.Errorf("预发计划中有无效资源 %s", f.Path)
		}
		seen[key] = true
	}
	return a, nil
}

func (a plan) gate(s jploc.AdaptiveSnapshot, install bool) error {
	l := s.Local
	n, err := strconv.Atoi(l.DiffNo)
	if err != nil || n < a.Diff || l.ServerRevision < a.Revision || l.Tag != "StellaSora_"+a.Region ||
		l.GameVersion != a.Game || l.ClientVersion != a.Client || l.PrefsGameVersion != a.Game || l.LauncherVersion != a.Client {
		return errors.New("区服、客户端或游戏版本与本包不匹配，请检查安装目录并完成游戏内更新")
	}
	if n == a.Diff && (l.ResVer != a.Res || s.CatalogSHA256 != a.Catalog) || n > a.Diff && l.ResVer == a.Res {
		return errors.New("当前差分序号与清单不匹配，请稍后重试")
	}
	if install && s.Maintenance && n == a.Diff {
		return errors.New("当前仍为维护期预下载版本。请等末包下发或开服，在游戏内更新和校验完毕，退出游戏后再安装")
	}
	return nil
}

func fileSHA(f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func checkedZip(f *os.File, expected string) (*zip.Reader, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	h, err := fileSHA(f)
	if err != nil {
		return nil, err
	}
	if h != expected {
		return nil, fmt.Errorf("%s 不完整或不属于本包，请重新解压原始压缩包", filepath.Base(f.Name()))
	}
	return zip.NewReader(f, st.Size())
}

func extractRuntime(dest string, z *zip.Reader) error {
	if err := os.Mkdir(dest, 0700); err != nil {
		return err
	}
	dir, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer dir.Close()
	remaining := int64(256 << 20)
	for _, f := range z.File {
		if !f.Mode().IsRegular() || !fs.ValidPath(f.Name) || strings.ContainsAny(f.Name, ":\\") || f.Name == "." || f.UncompressedSize64 > uint64(remaining) {
			return fmt.Errorf("运行库条目无效 %s", f.Name)
		}
		name, err := filepath.Localize(f.Name)
		if err != nil {
			return err
		}
		if err = dir.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		if err = expandFile(dir, name, f); err != nil {
			return err
		}
		remaining -= int64(f.UncompressedSize64)
	}
	return nil
}

func expandFile(root *os.Root, name string, f *zip.File) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, io.LimitReader(src, int64(f.UncompressedSize64)+1))
	closed := dst.Close()
	if err != nil {
		return err
	}
	if n != int64(f.UncompressedSize64) {
		return errors.New("运行库展开异常")
	}
	return closed
}

// The only supported extra targets are hot overrides of installation assets.
func (a plan) checkFiles(p jploc.Profile, files []jploc.File) error {
	records := map[string]jploc.File{}
	for _, f := range files {
		if _, dup := records[f.Path]; dup {
			return fmt.Errorf("资源重名 %s", f.Path)
		}
		records[f.Path] = f
	}
	for _, f := range a.Files {
		x, ok := records[f.Path]
		if ok && x.Layer != f.Layer {
			return fmt.Errorf("资源分类不符 %s", f.Path)
		}
		delete(records, f.Path)
		if strings.Contains(f.Path, "/InstallResource/") && strings.HasSuffix(f.Path, ".unity3d") {
			hot := "Persistent_Store/AssetBundles/" + filepath.Base(f.Path)
			y, exists := records[hot]
			if exists && y.Layer != strings.Replace(f.Layer, "_install", "_persistent", 1) {
				return fmt.Errorf("热更资源分类不符 %s", hot)
			}
			// An existing hot target also appears separately in the plan and
			// is consumed by its own iteration (plans are sorted by path).
			if exists && !containsTarget(a.Files, hot) {
				if p.GameTag == "StellaSora_CN" && ok {
					return fmt.Errorf("重复合并 %s", hot)
				}
				delete(records, hot)
				if p.GameTag == "StellaSora_CN" {
					ok = true
				}
			}
		}
		if !ok {
			return fmt.Errorf("缺少目标 %s", f.Path)
		}
	}
	if len(records) != 0 {
		return errors.New("出现预发范围以外的目标")
	}
	return nil
}

func containsTarget(files []jploc.File, path string) bool {
	for _, f := range files {
		if f.Path == path {
			return true
		}
	}
	return false
}
