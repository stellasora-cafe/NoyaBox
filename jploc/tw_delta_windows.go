// SPDX-License-Identifier: MIT

package jploc

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// This format is pinned by the client. Only the reviewed TW text and font delta and its exact
// inputs are accepted. No JP/CN feeds, executable payloads, or signing keys.
//
//go:embed baselines/tw-text-231.json
var twLockJSON []byte

// Keep the previous baseline for clients that still need to remove r4,
// including an interrupted removal during the official resource update.
//
//go:embed baselines/tw-text.json
var previousTWLockJSON []byte

const previousTWID = "tw-2.3.0-2612241425-r4"
const currentTWID = "tw-2.3.1-2612291823-r5"

type twRecord struct {
	File
	OriginalSize int64  `json:"original_size"`
	DeltaSize    int64  `json:"delta_size"`
	DeltaSHA     string `json:"delta_sha256"`
	CopyBytes    int64  `json:"copy_bytes"`
}
type twReview struct {
	Schema                           int
	Tag, ID, Game, Client, Res, Diff string
	Revision                         int64
	Catalog                          string `json:"catalog_sha256"`
	InstallCatalog                   string `json:"install_catalog_sha256"`
	Files                            []twRecord
}
type twLock struct {
	Parts     []string `json:"parts"`
	Size      int64
	SHA256    string
	ReviewSHA string            `json:"review_sha256"`
	ReadOnly  map[string]string `json:"read_only"`
	Review    twReview
}

const twInstall = "StellaSora_Data/StreamingAssets/InstallResource/"
const twModule = "tw_text"
const twBootText = "StellaSora_Data/data.unity3d"
const twTowerText = "ui_startower.tw.unity3d"

// Pin every UI and font container to its exact role and reviewed record.
// These are the two local font libraries and eight additional UI bundles
// whose selected MiSans preset differs between the two regional prefabs.
const twAssets = "Persistent_Store/AssetBundles/"

func reviewedTWContainer(f twRecord) bool {
	var want string
	switch f.Path {
	case twBootText:
		want = "boot_text"
	case twInstall + twTowerText, twAssets + twTowerText:
		want = "map_text"
	case twInstall + "font.unity3d", twAssets + "font.unity3d":
		want = "font_style"
	case twAssets + "ui_activity_20105.tw.unity3d", twAssets + "ui_activitystoryreview.tw.unity3d",
		twAssets + "ui_infinitytower.tw.unity3d", twAssets + "ui_soldier.tw.unity3d",
		twInstall + "ui_activity__400016.tw.unity3d", twInstall + "ui_play_tracehuntlevelselect.tw.unity3d",
		twInstall + "ui_soldier.tw.unity3d", twInstall + "ui_startowerlevelselect.tw.unity3d":
		want = "text_style"
	default:
		return false
	}
	if f.Layer != want {
		return false
	}
	lock, err := reviewedTW()
	if err != nil {
		return false
	}
	for _, expected := range lock.Review.Files {
		if f == expected {
			return true
		}
	}
	return false
}

func (f twRecord) installationFile() bool {
	return f.Path == twBootText || strings.HasPrefix(f.Path, twInstall)
}

func (lock twLock) profile() (Profile, error) {
	r := lock.Review
	if r.Tag != twGameTag || r.Schema != 1 || len(r.Files) == 0 || !validSegment(r.ID) ||
		r.Client == "" || r.Revision <= 0 || !digits.MatchString(r.Diff) || len(lock.ReadOnly) == 0 ||
		!digest.MatchString(r.Catalog) || !digest.MatchString(r.InstallCatalog) ||
		!digest.MatchString(lock.SHA256) || !digest.MatchString(lock.ReviewSHA) || lock.Size <= 0 || lock.Size > 128<<20 {
		return Profile{}, errors.New("台服文本基线无效")
	}
	for path, sum := range lock.ReadOnly {
		if !filepath.IsLocal(path) || !strings.HasSuffix(path, ".unity3d") || !digest.MatchString(sum) {
			return Profile{}, errors.New("台服只读资源基线无效")
		}
	}
	p := Profile{ID: "twtext", Namespace: "twtext", StagePrefix: ".twtext-", GameTag: twGameTag,
		Executable: "StellaSora.exe", DataDirName: "StellaSora_Data", AllowedExts: []string{".arcx", ".srt", ".unity3d"},
		Modules:     []Module{{twModule, "台服简体化", []string{"tables", "lua", "subtitles", "boot_text", "map_text", "font_style", "text_style"}}},
		textTargets: map[string]bool{}}
	nUI := 0
	for _, f := range r.Files {
		if _, readOnly := lock.ReadOnly[f.Path]; readOnly || p.textTargets[f.Path] {
			return Profile{}, errors.New("台服文本路径重复或与只读资源重叠")
		}
		switch f.Layer {
		case "map_text", "boot_text", "font_style", "text_style":
			if !reviewedTWContainer(f) {
				return Profile{}, errors.New("台服文字控件与已审核清单不一致")
			}
			nUI++
		case "lua":
			if f.Path != "Persistent_Store/Scripts/lua.arcx" {
				return Profile{}, errors.New("台服剧情路径无效")
			}
		case "tables":
			if f.Path != "Persistent_Store/Tables/data.arcx" {
				return Profile{}, errors.New("台服语言表路径无效")
			}
		case "subtitles":
			dir, base := filepath.Split(filepath.FromSlash(f.Path))
			folder := filepath.ToSlash(dir)
			if (folder != "Persistent_Store/Videos/" && folder != twInstall) || !strings.HasSuffix(base, "_TW.srt") ||
				f.OriginalSize <= 0 || f.OriginalSize > 1<<20 || f.PatchedSize > 1<<20 {
				return Profile{}, errors.New("台服字幕路径或长度无效")
			}
			// The official CN sentences change two installation-layer lengths.
			// Require an identical, pinned pair from the TW hot store, down to
			// the hashes on both sides. Never change the launcher manifest.
			if folder == twInstall && f.OriginalSize != f.PatchedSize && !r.hasHotSubtitle(f, base) {
				return Profile{}, errors.New("台服安装字幕与热更副本不一致")
			}
		default:
			return Profile{}, errors.New("台服文本清单包含非文本层")
		}
		if f.CopyBytes < 0 || f.CopyBytes > f.PatchedSize || f.DeltaSize < 14 || f.DeltaSize > 96<<20 || f.PatchedSize <= 0 || f.PatchedSize > 96<<20 ||
			f.OriginalSize <= 0 || f.OriginalSize > 96<<20 || !digest.MatchString(f.DeltaSHA) {
			return Profile{}, errors.New("台服文本条目无效")
		}
		p.textTargets[f.Path] = true
	}
	if (nUI != 0 || r.ID == previousTWID || r.ID == currentTWID) && nUI != 13 {
		return Profile{}, errors.New("启动文字、地图、字体与样式需要一起校验")
	}
	return p, r.release().Manifest.validateFor(p)
}

func (r twReview) hasHotSubtitle(f twRecord, base string) bool {
	for _, hot := range r.Files {
		if hot.Layer == "subtitles" && hot.Path == "Persistent_Store/Videos/"+base {
			return f.OriginalSize == hot.OriginalSize && f.PatchedSize == hot.PatchedSize &&
				f.OriginalSHA256 == hot.OriginalSHA256 && f.PatchedSHA256 == hot.PatchedSHA256
		}
	}
	return false
}

func (r twReview) release() Release {
	manifest := Manifest{ManifestVersion: 1, GameVersion: r.Game, ResVer: r.Res, ServerRevision: r.Revision}
	for _, f := range r.Files {
		manifest.Files = append(manifest.Files, f.File)
	}
	return Release{ID: r.ID, Manifest: manifest}
}

func reviewedTW() (twLock, error) {
	var lock twLock
	err := json.Unmarshal(twLockJSON, &lock)
	return lock, err
}

func previousTW() (twLock, error) {
	var lock twLock
	err := json.Unmarshal(previousTWLockJSON, &lock)
	return lock, err
}

// TWTextPackageName is the current package. Sessions with an older game
// or installation record use their own pinned review.
func TWTextPackageName() string {
	lock, err := reviewedTW()
	if err != nil || !validSegment(lock.Review.ID) {
		return ""
	}
	return lock.Review.ID + ".twp"
}

func twCheckEntry(f *zip.File, name string, limit int64, want string) ([]byte, error) {
	if f.Name != name || !f.Mode().IsRegular() || f.Method != zip.Store || f.UncompressedSize64 > uint64(limit) {
		return nil, errors.New("台服离线包条目无效")
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit || fmt.Sprintf("%x", sha256.Sum256(data)) != want {
		return nil, fmt.Errorf("台服离线包校验失败 %s", name)
	}
	return data, nil
}

// COPY operations refer only to the verified local file. Literal spans come
// only from the SHA-256 pinned archive. The final stream is hashed by stageFor.
func twReplay(src io.ReaderAt, delta []byte, rec twRecord) (io.Reader, error) {
	bad := errors.New("台服文本差异损坏")
	if len(delta) < 4 || string(delta[:4]) != "TWD1" {
		return nil, bad
	}
	delta = delta[4:]
	var parts []io.Reader
	var total, copied int64
	for len(delta) > 0 {
		if len(delta) < 9 || len(parts) >= 8192 {
			return nil, bad
		}
		op := delta[0]
		pos := int64(binary.LittleEndian.Uint32(delta[1:]))
		n := int64(binary.LittleEndian.Uint32(delta[5:]))
		delta = delta[9:]
		if n <= 0 || n > rec.PatchedSize-total {
			return nil, bad
		}
		switch op {
		case 0:
			if pos+n > rec.OriginalSize {
				return nil, bad
			}
			parts = append(parts, io.NewSectionReader(src, pos, n))
			copied += n
		case 1:
			if pos != 0 || n > int64(len(delta)) {
				return nil, bad
			}
			parts = append(parts, bytes.NewReader(delta[:n]))
			delta = delta[n:]
		default:
			return nil, bad
		}
		total += n
	}
	if total != rec.PatchedSize || copied != rec.CopyBytes {
		return nil, bad
	}
	return io.MultiReader(parts...), nil
}

type twSource struct {
	lock    twLock
	profile Profile
	root    string
	z       *zip.Reader
}

func (s *twSource) open(f *os.File) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != s.lock.Size {
		return errors.New("台服简体化差异包大小不符")
	}
	z, err := checkedZip(f, s.lock.SHA256)
	if err != nil {
		return err
	}
	if len(z.File) != 1+len(s.lock.Review.Files) {
		return errors.New("台服简体化差异包文件数不符")
	}
	if _, err = twCheckEntry(z.File[0], "review.json", 64<<10, s.lock.ReviewSHA); err != nil {
		return err
	}
	s.z = z
	return nil
}
func (s twSource) Load(ctx context.Context) (Release, error) {
	return s.lock.Review.release(), ctx.Err()
}
func (s twSource) Cache(ctx context.Context, dataDir string, r Release, files []File) error {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	wanted := map[string]File{}
	for _, f := range files {
		wanted[f.Path] = f
	}
	for i, rec := range s.lock.Review.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		expected, ok := wanted[rec.Path]
		if !ok {
			continue
		}
		if expected != rec.File {
			return errors.New("台服文本清单不一致")
		}
		if err := s.stageOne(dataDir, i, rec); err != nil {
			return fmt.Errorf("%s %w", rec.Path, err)
		}
		delete(wanted, rec.Path)
	}
	if len(wanted) != 0 {
		return errors.New("台服文本清单缺失")
	}
	return r.cacheManifestFor(dataDir, s.profile.Namespace, s.profile)
}
func (s twSource) stageOne(dataDir string, i int, rec twRecord) error {
	file, err := s.profile.target(s.root, rec.Path)
	if err != nil {
		return err
	}
	src, err := readLock(file)
	if err != nil {
		return err
	}
	defer src.Close()
	h, err := fileSHA(src)
	if err != nil || h != rec.OriginalSHA256 {
		return errors.New("原件校验失败")
	}
	delta, err := twCheckEntry(s.z.File[i+1], fmt.Sprintf("delta/%02d.bin", i), rec.DeltaSize, rec.DeltaSHA)
	if err != nil {
		return err
	}
	if int64(len(delta)) != rec.DeltaSize {
		return errors.New("文本差异长度不符")
	}
	var stream io.Reader
	if strings.HasSuffix(rec.Path, ".unity3d") {
		stream, err = twUnityReplay(src, delta, rec)
	} else {
		stream, err = twReplay(src, delta, rec)
	}
	if err != nil {
		return err
	}
	dest := blobPathFor(dataDir, s.profile.Namespace, rec.PatchedSHA256)
	tmp, err := stageFor(dest, stream, rec.PatchedSHA256, s.profile.StagePrefix)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, dest)
}
