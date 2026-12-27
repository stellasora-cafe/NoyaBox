// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

// Package updatefeed defines the signed Windows release shared by NoyaBox
// and the offline publisher. The original toolbox's tag is outside this record.
package updatefeed

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
)

const Origin = "https://assets-nova-cn.stellasora.cafe"
const publicKey = "gmdTyRRhEu1bylqPvXkWdraaXyr1RHhGBTBWg5r5p+I="

func PublicKey() ed25519.PublicKey {
	key, _ := base64.StdEncoding.DecodeString(publicKey)
	return key
}

type Release struct {
	Tag          string `json:"tag_name"`
	DownloadURL  string `json:"download_url"`
	InstallerURL string `json:"installer_url,omitempty"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	Signature    string `json:"signature"`
}

// Sign a fixed schema, independent of JSON whitespace, field order and the
// legacy compatibility alias. Valid fields never contain a newline.
func (r Release) Message() []byte {
	return fmt.Appendf(nil, "NoyaBox/windows-amd64/1\n%s\n%s\n%s\n%d\n%s\n",
		r.Tag, r.DownloadURL, r.InstallerURL, r.Size, r.SHA256)
}

var (
	stable = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})(\.(0|[1-9][0-9]{0,8})){2}$`)
	digest = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func (r Release) Verify(key ed25519.PublicKey) error {
	if !stable.MatchString(r.Tag) || r.Size <= 0 || r.Size > 256<<20 || !digest.MatchString(r.SHA256) ||
		r.DownloadURL != Origin+"/packages/NoyaBox-"+r.Tag+".exe" ||
		(r.InstallerURL != "" && r.InstallerURL != Origin+"/packages/NoyaBox-Setup-"+r.Tag+".exe") {
		return errors.New("尘沙工具箱更新清单无效")
	}
	sig, err := base64.StdEncoding.DecodeString(r.Signature)
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, r.Message(), sig) {
		return errors.New("尘沙工具箱更新签名无效")
	}
	return nil
}
