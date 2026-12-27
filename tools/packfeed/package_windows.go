// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/stellasora-cafe/noyabox/internal/packfeed"
	"github.com/stellasora-cafe/noyabox/internal/publisher"
	"github.com/stellasora-cafe/noyabox/jploc"
	"golang.org/x/sys/windows"
)

func (o options) target(pub ed25519.PublicKey) (packfeed.Release, error) {
	r := packfeed.Release{Schema: 1, Region: o.region, Game: o.game, Client: o.client, Revision: o.revision}
	if !r.ValidTarget() || r.Revision < 1 || r.Revision > packfeed.MaxRevision || o.input == "" || o.out == "" {
		return r, errors.New("请指定有效的 -region、-game、-client、-revision、-input 和 -out")
	}
	if r.Revision == 1 {
		if o.previous != "" {
			return r, errors.New("首版无需指定上一版清单")
		}
		return r, nil
	}
	if o.previous == "" {
		return r, errors.New("请通过 -previous 指定上一版签名清单")
	}
	f, err := os.Open(o.previous)
	if err != nil {
		return r, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, packfeed.MaxManifest+1))
	if err != nil {
		return r, err
	}
	prev, err := packfeed.Verify(b, pub)
	if err != nil {
		return r, err
	}
	if prev.Region != r.Region || prev.Game != r.Game || prev.Client != r.Client || prev.Revision+1 != r.Revision {
		return r, errors.New("上一版清单的区服、游戏、客户端或修订号不符")
	}
	return r, nil
}

func prepare(o options, keyPath string, pub ed25519.PublicKey) (string, error) {
	r, err := o.target(pub)
	if err != nil {
		return "", err
	}
	dest := filepath.Clean(o.out)
	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("输出目录已存在 %s", dest)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	parent := filepath.Dir(dest)
	if err = os.MkdirAll(parent, 0755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, ".packfeed-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	packages := filepath.Join(tmp, "packages")
	if err = os.Mkdir(packages, 0755); err != nil {
		return "", err
	}
	var output *zip.Writer
	var file *os.File
	if !o.manifestOnly {
		label := "JP_ZH"
		if r.Region == "CN" {
			label = "CN_Art"
		}
		name := fmt.Sprintf("StellaSora_%s_v%s_Adaptive.zip", label, r.Game)
		file, err = os.Create(filepath.Join(tmp, name))
		if err != nil {
			return "", err
		}
		defer func() {
			if file != nil {
				file.Close()
			}
		}()
		output = zip.NewWriter(file)
	}
	r.Resources, err = stage(o.input, "resources.pack", packages, output, &r)
	if err != nil {
		return "", fmt.Errorf("资源包校验失败 %w", err)
	}
	r.Runtime, err = stage(o.input, "runtime.pack", packages, output, &r)
	if err != nil {
		return "", fmt.Errorf("运行库校验失败 %w", err)
	}
	data, err := sign(r, keyPath, pub)
	if err != nil {
		return "", err
	}
	if output != nil {
		w, err := output.CreateHeader(&zip.FileHeader{Name: "adaptive.json", Method: zip.Store})
		if err != nil {
			return "", err
		}
		if _, err = w.Write(data); err != nil {
			return "", err
		}
		if err = output.Close(); err != nil {
			return "", err
		}
		err = file.Close()
		file = nil
		if err != nil {
			return "", err
		}
	}
	if err = os.WriteFile(filepath.Join(packages, r.Filename()), data, 0644); err != nil {
		return "", err
	}
	if err = publisher.MoveNew(tmp, dest); err != nil {
		return "", err
	}
	return filepath.Join(dest, "packages", r.Filename()), nil
}

func sign(r packfeed.Release, path string, pub ed25519.PublicKey) ([]byte, error) {
	key, err := publisher.LoadKey(path)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	if !key.Public().(ed25519.PublicKey).Equal(pub) {
		return nil, errors.New("基础包发布密钥与内置公钥不匹配")
	}
	data, err := r.Sign(key)
	if err != nil {
		return nil, err
	}
	_, err = packfeed.Verify(data, pub)
	return data, err
}

// Hold the same read-only handle from plan validation through hashing. The
// manifest, chunks and offline archive must all describe the same bytes.
func stage(dir, name, packages string, output *zip.Writer, r *packfeed.Release) (packfeed.Pack, error) {
	var p packfeed.Pack
	path := filepath.Join(dir, name)
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return p, err
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return p, fmt.Errorf("%s %w", path, err)
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return p, err
	}
	p.Size = st.Size()
	if !st.Mode().IsRegular() || p.Size <= 0 || p.Size > 16<<30 || (name == "runtime.pack" && p.Size > 256<<20) {
		return p, errors.New("无效的基础包文件或大小")
	}
	z, err := zip.NewReader(f, p.Size)
	if err != nil {
		return p, err
	}
	if err = checkContents(z, name, r); err != nil {
		return p, err
	}

	dst := io.Discard
	if output != nil {
		dst, err = output.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return p, err
		}
	}
	whole := sha256.New()
	buf := make([]byte, packfeed.ChunkSize)
	for remaining := p.Size; remaining > 0; remaining -= packfeed.ChunkSize {
		part := buf[:min(remaining, packfeed.ChunkSize)]
		if _, err = io.ReadFull(f, part); err != nil {
			return p, err
		}
		whole.Write(part)
		if _, err = dst.Write(part); err != nil {
			return p, err
		}
		if output != nil {
			tmp := filepath.Join(packages, fmt.Sprintf("%s.part%d", name, len(p.Parts)))
			if err = os.WriteFile(tmp, part, 0644); err != nil {
				return p, err
			}
		}
		p.Parts = append(p.Parts, fmt.Sprintf("%x", sha256.Sum256(part)))
	}
	p.SHA256 = hex.EncodeToString(whole.Sum(nil))
	if output != nil {
		for i := range p.Parts {
			suffix := fmt.Sprintf(".part%d", i)
			if err = publisher.MoveNew(filepath.Join(packages, name+suffix), filepath.Join(packages, p.SHA256+suffix)); err != nil {
				return p, err
			}
		}
	}
	return p, nil
}

func checkContents(z *zip.Reader, name string, r *packfeed.Release) error {
	members := make(map[string]*zip.File, len(z.File))
	for _, f := range z.File {
		k := strings.ToLower(f.Name)
		if _, err := filepath.Localize(f.Name); err != nil || !f.Mode().IsRegular() || members[k] != nil || f.Name == "." {
			return fmt.Errorf("压缩包条目无效或重复 %q", f.Name)
		}
		members[k] = f
	}
	if name == "runtime.pack" {
		for _, key := range []string{"app/runtime.py", "python.exe"} {
			if f := members[key]; f == nil || f.Name != key || f.UncompressedSize64 == 0 {
				return fmt.Errorf("运行库缺少 %s", key)
			}
		}
		remaining := uint64(256 << 20)
		for _, f := range z.File {
			if f.UncompressedSize64 > remaining {
				return errors.New("运行库展开后超出限制")
			}
			remaining -= f.UncompressedSize64
			if err := checkMember(f, ""); err != nil {
				return err
			}
		}
		return nil
	}
	profile := jploc.JPProfile()
	if r.Region == "CN" {
		profile = jploc.CNUncensorProfile()
	}
	plan, err := jploc.ReadAdaptivePlan(z, profile)
	if err != nil {
		return err
	}
	if plan.Region != r.Region || plan.Game != r.Game || plan.Client != r.Client {
		return errors.New("计划区服、游戏或客户端与指定版本不符")
	}
	r.Res, r.Catalog, r.Diff, r.ServerRevision = plan.Res, plan.Catalog, plan.Diff, plan.Revision
	for _, target := range plan.Files {
		key := "payload/" + target.Path
		f := members[strings.ToLower(key)]
		if f == nil || f.Name != key || f.UncompressedSize64 != uint64(target.PatchedSize) {
			return fmt.Errorf("资源缺失或长度不符 %s", key)
		}
		if err := checkMember(f, target.PatchedSHA256); err != nil {
			return err
		}
	}
	return nil
}

func checkMember(f *zip.File, expected string) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	if expected == "" {
		// Drain the runtime entry for CRC validation. Its signed hash covers
		// the whole runtime archive rather than individual unpacked files.
		_, err := io.Copy(io.Discard, src)
		return err
	}
	digest := sha256.New()
	if _, err = io.Copy(digest, src); err != nil {
		return fmt.Errorf("无法完整读取 %s %w", f.Name, err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected {
		return fmt.Errorf("资源内容与计划不符 %s", f.Name)
	}
	return nil
}
