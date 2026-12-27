// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

// Command updatefeed prepares a signed NoyaBox release locally on Windows.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/stellasora-cafe/noyabox/internal/publisher"
	"github.com/stellasora-cafe/noyabox/internal/updatefeed"
)

func main() {
	initOnly := flag.Bool("init", false, "初始化当前 Windows 用户的发布密钥并输出公钥")
	tag := flag.String("version", "", "发布标签，例如 v1.0.0")
	flag.Parse()
	if flag.NArg() != 0 || *initOnly == (*tag != "") {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*initOnly, *tag, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(initOnly bool, tag string, stdout io.Writer) error {
	path, err := publisher.KeyPath(publisher.Toolbox)
	if err != nil {
		return err
	}
	if initOnly {
		pub, err := publisher.InitKey(path)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(pub))
		return err
	}
	dir, err := prepare("build", tag, path, updatefeed.PublicKey())
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, dir)
	return err
}

const (
	firstTag   = "v1.0.0"
	legacyTag  = "v2.3.2"
	legacyName = "ss-cafe-tool-" + legacyTag + ".exe"
)

var stable = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})(\.(0|[1-9][0-9]{0,8})){2}$`)

type manifest struct {
	Tag     string             `json:"tag_name"`
	NoyaBox updatefeed.Release `json:"noyabox"`
}

func prepare(build, tag, path string, pub ed25519.PublicKey) (string, error) {
	if !stable.MatchString(tag) {
		return "", errors.New("请使用 vX.Y.Z 格式的正式版本号")
	}
	key, err := publisher.LoadKey(path)
	if err != nil {
		return "", err
	}
	defer clear(key)
	if !key.Public().(ed25519.PublicKey).Equal(pub) {
		return "", errors.New("当前 Windows 用户的发布密钥与内置公钥不匹配")
	}
	dest := filepath.Join(build, "updatefeed-"+tag)
	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("发布目录已存在，请先核对并移走 %s", dest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	dir, err := os.MkdirTemp(build, ".updatefeed-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	packages := filepath.Join(dir, "packages")
	if err := os.Mkdir(packages, 0755); err != nil {
		return "", err
	}
	var sums bytes.Buffer
	portable := "NoyaBox-" + tag + ".exe"
	setup := "NoyaBox-Setup-" + tag + ".exe"
	size, digest, err := stage(filepath.Join(build, portable), packages, portable, &sums)
	if err != nil {
		return "", err
	}
	if _, _, err := stage(filepath.Join(build, setup), packages, setup, &sums); err != nil {
		return "", err
	}
	if tag == firstTag {
		// Copy from the staged bytes, so the legacy alias has the same digest.
		if _, _, err := stage(filepath.Join(packages, portable), packages, legacyName, &sums); err != nil {
			return "", err
		}
	}
	release := updatefeed.Release{
		Tag:          tag,
		DownloadURL:  updatefeed.Origin + "/packages/" + portable,
		InstallerURL: updatefeed.Origin + "/packages/" + setup,
		Size:         size,
		SHA256:       digest,
	}
	release.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, release.Message()))
	if err := release.Verify(pub); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(manifest{Tag: legacyTag, NoyaBox: release}, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums.Bytes(), 0644); err != nil {
		return "", err
	}
	if err := os.Mkdir(filepath.Join(dir, "toolbox"), 0755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "toolbox", "latest.json"), append(data, '\n'), 0644); err != nil {
		return "", err
	}
	if err := publisher.MoveNew(dir, dest); err != nil {
		return "", err
	}
	return dest, nil
}

func stage(src, packages, name string, sums io.Writer) (int64, string, error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return 0, "", fmt.Errorf("构建产物无效: %s", src)
	}
	out, err := os.OpenFile(filepath.Join(packages, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return 0, "", err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), f)
	closeErr := out.Close()
	if err != nil {
		return 0, "", err
	}
	if closeErr != nil {
		return 0, "", closeErr
	}
	if n != info.Size() {
		return 0, "", fmt.Errorf("复制时构建产物的长度发生变化: %s", src)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	fmt.Fprintf(sums, "%s  packages/%s\n", digest, name)
	return n, digest, nil
}
