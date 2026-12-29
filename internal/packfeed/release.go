// Package packfeed describes an immutable pair of adaptive packs. A signature
// authorizes the runtime as well as the resources, never a URL or local path.
package packfeed

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	PublicKey         = "YztHCRRBnu4QZsRLwexHfsfvbGXHM1AurTDgm15gXUc"
	ChunkSize   int64 = 8 << 20
	MaxManifest       = 512 << 10
	MaxRevision       = 1024
	domain            = "NoyaBox/adaptive/windows-amd64/1\n"
)

type Pack struct {
	SHA256 string   `json:"sha256"`
	Size   int64    `json:"size"`
	Parts  []string `json:"parts"`
}

type Release struct {
	Schema         int    `json:"schema"`
	Revision       int    `json:"revision"`
	Region         string `json:"region"`
	Game           string `json:"game_version"`
	Client         string `json:"client"`
	Res            string `json:"res_ver"`
	Catalog        string `json:"catalog_sha256"`
	Diff           int    `json:"diff_no"`
	ServerRevision int64  `json:"server_revision"`
	Resources      Pack   `json:"resources"`
	Runtime        Pack   `json:"runtime"`
}

var (
	hash     = regexp.MustCompile("^[0-9a-f]{64}$")
	version  = regexp.MustCompile(`^[0-9]{1,8}(\.[0-9]{1,8}){1,3}$`)
	resource = regexp.MustCompile("^[0-9]{1,32}$")
)

func (r Release) Filename() string {
	return fmt.Sprintf("base-%s-%s-%s-r%d.json", strings.ToLower(r.Region), r.Game, r.Client, r.Revision)
}

func (r Release) ValidTarget() bool {
	return (r.Region == "JP" || r.Region == "CN") && version.MatchString(r.Game) && version.MatchString(r.Client)
}

func (p Pack) valid(max int64) bool {
	if !hash.MatchString(p.SHA256) || p.Size <= 0 || p.Size > max || int64(len(p.Parts)) != (p.Size-1)/ChunkSize+1 {
		return false
	}
	for _, part := range p.Parts {
		if !hash.MatchString(part) {
			return false
		}
	}
	return len(p.Parts) > 1 || p.Parts[0] == p.SHA256
}

func (r Release) Validate() error {
	if r.Schema != 1 || r.Revision < 1 || r.Revision > MaxRevision || !r.ValidTarget() ||
		!resource.MatchString(r.Res) || !hash.MatchString(r.Catalog) || r.Diff < 0 || r.Diff > 100000 || r.ServerRevision <= 0 {
		return errors.New("基础包版本或清单格式不兼容")
	}
	if !r.Resources.valid(16<<30) || !r.Runtime.valid(256<<20) || r.Resources.SHA256 == r.Runtime.SHA256 {
		return errors.New("基础包大小、摘要或分片信息无效")
	}
	return nil
}

type envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func (r Release) Sign(key ed25519.PrivateKey) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("基础包签名密钥无效")
	}
	payload, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{payload, ed25519.Sign(key, append([]byte(domain), payload...))})
}

var ErrSignature = errors.New("基础包清单签名无效")

func Verify(data []byte, key ed25519.PublicKey) (Release, error) {
	var env envelope
	var r Release
	if len(data) > MaxManifest || len(key) != ed25519.PublicKeySize || json.Unmarshal(data, &env) != nil ||
		!ed25519.Verify(key, append([]byte(domain), env.Payload...), env.Signature) {
		return r, ErrSignature
	}
	// Require the canonical v1 representation, including an explicit zero diff.
	if json.Unmarshal(env.Payload, &r) != nil {
		return Release{}, errors.New("基础包清单无法读取")
	}
	if err := r.Validate(); err != nil {
		return Release{}, err
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(canonical, env.Payload) {
		return Release{}, errors.New("基础包清单字段不符合协议")
	}
	return r, nil
}
