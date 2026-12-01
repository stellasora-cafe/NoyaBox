package jploc

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type LocalSource struct {
	Path, ReleaseID string
	Profile         *Profile
}

func (s LocalSource) withProfile(profile Profile) LocalSource {
	if s.Profile == nil {
		s.Profile = &profile
	}
	return s
}

type packageReader struct {
	open  func(string) (io.ReadCloser, error)
	close func() error
}

func (s LocalSource) reader() (packageReader, error) {
	info, e := os.Stat(s.Path)
	if e != nil {
		return packageReader{}, e
	}
	if info.IsDir() {
		root, e := os.OpenRoot(s.Path)
		if e != nil {
			return packageReader{}, e
		}
		return packageReader{func(p string) (io.ReadCloser, error) { return root.Open(filepath.FromSlash(p)) }, root.Close}, nil
	}
	z, e := zip.OpenReader(s.Path)
	if e != nil {
		return packageReader{}, e
	}
	files := map[string]*zip.File{}
	manifest := ""
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		for _, seg := range strings.Split(name, "/") {
			if !validSegment(seg) {
				z.Close()
				return packageReader{}, fmt.Errorf("unsafe zip path %q", f.Name)
			}
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if _, ok := files[name]; ok {
			z.Close()
			return packageReader{}, fmt.Errorf("duplicate zip path %q", name)
		}
		files[name] = f
		if path.Base(name) == "manifest.json" {
			if manifest != "" {
				z.Close()
				return packageReader{}, errors.New("ambiguous zip manifest")
			}
			manifest = name
		}
	}
	if manifest == "" {
		z.Close()
		return packageReader{}, errors.New("missing zip manifest")
	}
	return packageReader{func(name string) (io.ReadCloser, error) {
		f := files[path.Join(path.Dir(manifest), name)]
		if f == nil {
			return nil, fmt.Errorf("%s: %w", name, os.ErrNotExist)
		}
		return f.Open()
	}, z.Close}, nil
}
func (s LocalSource) Load(ctx context.Context) (Release, error) {
	if e := ctx.Err(); e != nil {
		return Release{}, e
	}
	p, e := s.reader()
	if e != nil {
		return Release{}, e
	}
	defer p.close()
	f, e := p.open("manifest.json")
	if e != nil {
		return Release{}, e
	}
	defer f.Close()
	m, e := decodeManifestFor(f, profileOrJP(s.Profile))
	if e != nil {
		return Release{}, e
	}
	id := s.ReleaseID
	if id == "" {
		id = m.GameVersion + "_" + m.ResVer
	}
	if !validSegment(id) {
		return Release{}, errors.New("invalid release ID")
	}
	return Release{id, m, ""}, nil
}
func (s LocalSource) Cache(ctx context.Context, data string, r Release, files []File) error {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	profile := profileOrJP(s.Profile)
	p, e := s.reader()
	if e != nil {
		return e
	}
	defer p.close()
	for _, f := range files {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = profile.ValidateRelativeTargetPath(f.Path); e != nil {
			return e
		}
		if !digest.MatchString(f.PatchedSHA256) {
			return errors.New("invalid blob digest")
		}
		dest := blobPathFor(data, profile.Namespace, f.PatchedSHA256)
		if h, _ := fileHash(dest); h == f.PatchedSHA256 {
			continue
		}
		in, e := p.open("payload/" + f.Path)
		if e != nil {
			return e
		}
		tmp, e := stageFor(dest, io.LimitReader(in, f.PatchedSize+1), f.PatchedSHA256, profile.StagePrefix)
		in.Close()
		if e != nil {
			return e
		}
		info, e := os.Stat(tmp)
		if e == nil && info.Size() != f.PatchedSize {
			e = fmt.Errorf("size mismatch: %s", f.Path)
		}
		if e == nil {
			e = os.Rename(tmp, dest)
		}
		if e != nil {
			os.Remove(tmp)
			return e
		}
	}
	return r.cacheManifestFor(data, profile.Namespace, profile)
}
