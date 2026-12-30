package jploc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const DefaultBaseURL = "https://assets-nova-jp.stellasora.cafe"

// DefaultCNBaseURL is the public release endpoint for CN uncensor patches.
const DefaultCNBaseURL = "https://assets-nova-cn.stellasora.cafe"

type File struct {
	Layer          string `json:"layer"`
	Path           string `json:"path"`
	OriginalSHA256 string `json:"original_sha256"`
	PatchedSHA256  string `json:"patched_sha256"`
	PatchedSize    int64  `json:"patched_size"`
}
type Manifest struct {
	ManifestVersion int    `json:"manifest_version"`
	GameVersion     string `json:"game_version"`
	ResVer          string `json:"res_ver"`
	ServerRevision  int64  `json:"server_revision"`
	Files           []File `json:"files"`
}
type Latest struct {
	SchemaVersion  int             `json:"schema_version"`
	ReleaseID      string          `json:"release_id"`
	GameVersion    string          `json:"game_version"`
	ResVer         string          `json:"res_ver"`
	ServerRevision int64           `json:"server_revision"`
	PublishedAt    string          `json:"published_at"`
	ManifestURL    string          `json:"manifest_url"`
	BlobsBaseURL   string          `json:"blobs_base_url"`
	Modules        json.RawMessage `json:"modules"`
	OfflinePackage json.RawMessage `json:"offline_package"`
}
type Release struct {
	ID           string
	Manifest     Manifest
	BlobsBaseURL string
}

func (r Release) cacheManifest(dataDir string) error {
	return r.cacheManifestFor(dataDir, "jploc", JPProfile())
}
func (r Release) cacheManifestFor(dataDir, namespace string, profile Profile) error {
	if !validSegment(r.ID) {
		return errors.New("invalid release ID")
	}
	if err := r.Manifest.validateFor(profile); err != nil {
		return err
	}
	return writeJSONFor(filepath.Join(dataDir, namespace, "cache", "releases", r.ID, "manifest.json"), r.Manifest, profile.StagePrefix)
}

type Source interface {
	Load(context.Context) (Release, error)
	// Cache persists the release manifest and the selected blobs under the application data directory.
	// Passing an empty file list registers a release for Inspect without downloading payloads.
	Cache(context.Context, string, Release, []File) error
}

var digest = regexp.MustCompile("^[0-9a-f]{64}$")
var digits = regexp.MustCompile("^[0-9]+$")

func (m Manifest) validate() error {
	return m.validateFor(JPProfile())
}
func (m Manifest) validateFor(profile Profile) error {
	if m.ManifestVersion != 1 || !digits.MatchString(m.ResVer) || m.GameVersion == "" || len(m.Files) == 0 {
		return errors.New("无效的补丁清单")
	}
	seen := map[string]bool{}
	for _, f := range m.Files {
		if err := profile.ValidateRelativeTargetPath(f.Path); err != nil {
			return err
		}
		k := strings.ToLower(f.Path)
		if seen[k] || profile.ModuleFor(f.Layer) == "" || !digest.MatchString(f.OriginalSHA256) || !digest.MatchString(f.PatchedSHA256) || f.OriginalSHA256 == f.PatchedSHA256 || f.PatchedSize < 0 {
			return fmt.Errorf("清单记录无效 %s", f.Path)
		}
		seen[k] = true
	}
	return nil
}
func decodeManifest(r io.Reader) (Manifest, error) {
	return decodeManifestFor(r, JPProfile())
}
func decodeManifestFor(r io.Reader, profile Profile) (Manifest, error) {
	type wireFile File
	var w struct {
		ManifestVersion int    `json:"manifest_version"`
		Schema          int    `json:"schema"`
		GameVersion     string `json:"game_version"`
		ResVer          string `json:"res_ver"`
		ServerRevision  int64  `json:"server_revision"`
		OldRevision     int64  `json:"server_res_ver"`
		Files           []struct {
			wireFile
			Hash    string `json:"patch_sha256"`
			Size    *int64 `json:"size"`
			NewSize *int64 `json:"patched_size"`
		}
	}
	if err := json.NewDecoder(r).Decode(&w); err != nil {
		return Manifest{}, err
	}
	m := Manifest{ManifestVersion: w.ManifestVersion, GameVersion: w.GameVersion, ResVer: w.ResVer, ServerRevision: w.ServerRevision}
	if m.ManifestVersion == 0 {
		m.ManifestVersion = w.Schema
	}
	if m.ServerRevision == 0 {
		m.ServerRevision = w.OldRevision
	}
	for _, x := range w.Files {
		f := File(x.wireFile)
		if f.PatchedSHA256 == "" {
			f.PatchedSHA256 = x.Hash
		}
		switch {
		case x.NewSize != nil:
			f.PatchedSize = *x.NewSize
		case x.Size != nil:
			f.PatchedSize = *x.Size
		default:
			return m, fmt.Errorf("missing patched size: %s", f.Path)
		}
		m.Files = append(m.Files, f)
	}
	return m, m.validateFor(profile)
}
func fileHash(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}
func blobPath(data, sha string) string { return blobPathFor(data, "jploc", sha) }
func blobPathFor(data, namespace, sha string) string {
	return filepath.Join(data, namespace, "cache", "blobs", sha)
}

// stage writes beside the destination so the final rename stays on the same volume.
func stage(dest string, r io.Reader, sha string) (string, error) {
	return stageFor(dest, r, sha, ".jploc-")
}
func stageFor(dest string, r io.Reader, sha, prefix string) (string, error) {
	if e := os.MkdirAll(filepath.Dir(dest), 0755); e != nil {
		return "", e
	}
	f, e := os.CreateTemp(filepath.Dir(dest), prefix+"*")
	if e != nil {
		return "", e
	}
	h := sha256.New()
	_, e = io.Copy(io.MultiWriter(f, h), r)
	e = errors.Join(e, f.Close())
	if e == nil && sha != "" && hex.EncodeToString(h.Sum(nil)) != sha {
		e = evidence.WithFile(fmt.Errorf("SHA-256 校验失败"), evidence.SHA("", sha, hex.EncodeToString(h.Sum(nil))))
	}
	if e != nil {
		os.Remove(f.Name())
		return "", e
	}
	return f.Name(), nil
}
func writeJSON(path string, v any) error {
	return writeJSONFor(path, v, ".jploc-")
}
func writeJSONFor(path string, v any, prefix string) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	t, e := stageFor(path, strings.NewReader(string(b)), "", prefix)
	if e != nil {
		return e
	}
	defer os.Remove(t)
	return os.Rename(t, path)
}
