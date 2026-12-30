// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/updatefeed"
)

type updateClient struct {
	failure    func(error)
	client     *http.Client
	key        ed25519.PublicKey
	local, dir string
	limiter    *downloadLimiter
}

func (c updateClient) cache() string { return filepath.Join(c.dir, "noyabox-update.bin") }

func (c updateClient) check(ctx context.Context, interactive bool, downloading func(string)) (updatefeed.Release, string, string) {
	none := updatefeed.Release{}
	if ctx.Err() != nil {
		return none, "", ""
	}
	client := *c.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	var feed toolboxRelease
	feedErr := readToolboxJSON(probe, &client, toolboxUpdateMirrorURL, &feed)
	cancel()
	if ctx.Err() != nil {
		return none, "", ""
	}
	if feedErr != nil || feed.NoyaBox == nil {
		if feedErr != nil {
			evidence.Note(ctx, evidence.Step{Level: "WARN", Result: "failed", Detail: feedErr.Error()})
			if !interactive && c.failure != nil {
				c.failure(feedErr)
			}
		}
		if interactive {
			status, link := checkToolboxUpdate(ctx, c.local, &client, "", toolboxGitHubReleaseURL)
			return none, status, link
		}
		return none, "工具箱：暂时无法检查更新。", ""
	}
	r := *feed.NoyaBox
	if err := r.Verify(c.key); err != nil {
		if c.failure != nil {
			c.failure(diagnosed{kindSignature, evidence.Capture(err)})
		}
		return none, "工具箱：更新信息未通过验证。", ""
	}
	status, page := toolboxReleaseStatus(c.local, r.Tag)
	if page == "" || !stableTag.MatchString(c.local) {
		return none, status, page
	}
	downloading(r.Tag)
	evidence.Phase(ctx, "app", "download")
	if err := c.download(ctx, &client, r); err != nil {
		if c.failure != nil && ctx.Err() == nil {
			c.failure(err)
		}
		return none, "工具箱：" + r.Tag + " 下载或校验失败，可重新检查更新。", page
	}
	return r, "工具箱：" + r.Tag + " 已就绪，重启即可更新。", page
}

func copyVerified(dst io.Writer, src io.Reader, r updatefeed.Release) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, r.Size+1))
	if err != nil {
		return err
	}
	if n != r.Size || hex.EncodeToString(h.Sum(nil)) != r.SHA256 {
		file := evidence.SHA("noyabox-update.bin", r.SHA256, hex.EncodeToString(h.Sum(nil)))
		file.ExpectedBytes = evidence.Size(r.Size)
		file.ActualBytes = evidence.Size(n)
		return diagnosed{kindUpdateHash, evidence.WithFile(errors.New("更新文件校验失败"), file)}
	}
	return nil
}

func verifiedFile(dst io.Writer, path string, r updatefeed.Release) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() != r.Size {
		return errors.New("更新文件大小不符")
	}
	return copyVerified(dst, f, r)
}

// Keep a verified download across normal exits. A new launch always asks
// for the current signed release before using the cache.
func (c updateClient) download(ctx context.Context, client *http.Client, r updatefeed.Release) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := r.Verify(c.key); err != nil {
		return err
	}
	evidence.Phase(ctx, "app", "cache")
	if verifiedFile(io.Discard, c.cache(), r) == nil {
		evidence.Note(ctx, evidence.Step{Detail: "更新缓存命中"})
		return ctx.Err()
	}
	evidence.Phase(ctx, "app", "download")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.DownloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := evidence.Do(client, req, evidence.Update)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength >= 0 && res.ContentLength != r.Size {
		return evidence.WithFile(evidence.Status(fmt.Errorf("无法下载完整更新 HTTP %d", res.StatusCode), res.StatusCode), evidence.File{ExpectedBytes: evidence.Size(r.Size), ActualBytes: evidence.Size(res.ContentLength)})
	}
	tmp, err := os.CreateTemp(c.dir, ".noyabox-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	out := downloadWriter{ctx: ctx, target: tmp, rate: &downloadRate{limiter: c.limiter}}
	evidence.Phase(ctx, "app", "verify_file")
	if err := errors.Join(copyVerified(out, res.Body, r), tmp.Sync(), tmp.Close(), ctx.Err()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.cache())
}

type updateSwap struct {
	target, staged string
}

const backupSuffix = ".noyabox-previous"
const receiptName = "noyabox-update-receipt.json"

type updateReceipt struct {
	Path, Version, PreviousSHA256 string
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Recheck bytes while copying to the executable's volume. No running file
// is renamed until the UI has checked again that all writers are idle.
func (c updateClient) prepare(target string, r updatefeed.Release) (updateSwap, error) {
	var zero updateSwap
	if err := r.Verify(c.key); err != nil {
		return zero, err
	}
	if !stableTag.MatchString(c.local) || !newerVersion(strings.TrimPrefix(r.Tag, "v"), strings.TrimPrefix(c.local, "v")) {
		return zero, errors.New("该版本无需安装")
	}
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(target), ".exe") {
		return zero, errors.New("找不到工具箱程序")
	}
	if _, err = os.Lstat(target + backupSuffix); !os.IsNotExist(err) {
		return zero, errors.New("请先检查上次更新保留的备份")
	}
	digest, err := fileDigest(target)
	if err != nil {
		return zero, err
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".noyabox-install-*.tmp")
	if err != nil {
		return zero, err
	}
	if err = errors.Join(verifiedFile(f, c.cache(), r), f.Sync(), f.Close()); err != nil {
		os.Remove(f.Name())
		return zero, err
	}
	root, err := os.OpenRoot(c.dir)
	if err == nil {
		err = writeMetadata(root, receiptName, updateReceipt{target, r.Tag, digest})
		root.Close()
	}
	if err != nil {
		os.Remove(f.Name())
		return zero, err
	}
	return updateSwap{target, f.Name()}, nil
}

func (s updateSwap) commit() error {
	old := s.target + backupSuffix
	if err := moveUpdateFile(s.target, old); err != nil {
		return replaceFailure(err, true)
	}
	if err := moveUpdateFile(s.staged, s.target); err != nil {
		if restore := moveUpdateFile(old, s.target); restore != nil {
			return diagnosed{kindRestore, errors.Join(evidence.Capture(err), fmt.Errorf("恢复失败，原程序保留在备份中：%w", evidence.Capture(restore)))}
		}
		return replaceFailure(err, true)
	}
	return nil
}

// A successful next launch can retire only its own recorded previous binary.
// Never remove an unrelated file merely because its name looks like a backup.
func (c updateClient) finish(target string) {
	path := filepath.Join(c.dir, receiptName)
	data, err := os.ReadFile(path)
	var receipt updateReceipt
	if err != nil || json.Unmarshal(data, &receipt) != nil || receipt.Path != target || receipt.Version != c.local {
		return
	}
	old := target + backupSuffix
	digest, err := fileDigest(old)
	if err != nil || digest != receipt.PreviousSHA256 {
		return
	}
	for range 20 {
		if os.Remove(old) == nil {
			os.Remove(c.cache())
			os.Remove(path)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
