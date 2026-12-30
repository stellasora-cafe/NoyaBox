// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The launcher catalog uses a public, per-request checksum for its GET protocol.
func (profile regionProfile) catalogRequest(ctx context.Context, resource string, data any) error {
	if profile.api == "" || profile.id == regionBili {
		return errors.New("该区服不使用悠星版本服务")
	}
	head := struct {
		Tag     string `json:"game_tag"`
		Time    int64  `json:"time"`
		Version string `json:"version"`
	}{profile.tag, time.Now().Unix(), profile.version}
	body, err := json.Marshal(head)
	if err != nil {
		return err
	}
	sum := md5.Sum(append(body, profile.salt...))
	header := fmt.Sprintf(`{"head":%s,"sign":"%s"}`, body, hex.EncodeToString(sum[:]))
	var response struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := getJSON(ctx, profile.api+resource, header, &response); err != nil {
		return err
	}
	if response.Code != 200 || len(response.Data) == 0 {
		return fmt.Errorf("悠星版本服务返回错误 %d", response.Code)
	}
	return json.Unmarshal(response.Data, data)
}

var httpClient = &http.Client{
	Timeout: 30 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.User != nil || len(via) > 5 ||
			(via[0].Header.Get("Authorization") != "" && req.URL.Host != via[0].URL.Host) {
			return errors.New("下载地址重定向无效")
		}
		return nil
	},
}

func get(ctx context.Context, raw, auth string) (*http.Response, error) {
	return getFrom(ctx, raw, auth, 0)
}

func getFrom(ctx context.Context, raw, auth string, offset int64) (*http.Response, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, errors.New("下载地址无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	if u.Host == "pkg.biligame.com" || u.Host == "pkgdl.biligame.net" {
		req.Header.Set("User-Agent", "NoyaBox")
	}
	if u.Query().Has("nocache") {
		req.Header.Set("Cache-Control", "no-cache")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		req.Header.Set("Accept-Encoding", "identity")
	}
	response, err := evidence.Do(httpClient, req, evidence.Startup)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK && !(offset > 0 && response.StatusCode == http.StatusPartialContent) {
		response.Body.Close()
		return nil, evidence.Status(fmt.Errorf("下载失败：HTTP %d", response.StatusCode), response.StatusCode)
	}
	return response, nil
}

func getJSON(ctx context.Context, raw, auth string, target any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := get(ctx, raw, auth)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(target)
}

type release struct {
	profile regionProfile
	manifest
	source string
	cdns   []string
}

type gameVersion struct {
	Params  []string `json:"game_start_params"`
	Version string   `json:"game_latest_version"`
	Basis   string   `json:"game_latest_file_path"`
	Exe     string   `json:"game_start_exe_name"`
}

func (profile regionProfile) latestGame(ctx context.Context) (gameVersion, error) {
	if profile.id == regionBili {
		return profile.biliGame(ctx)
	}
	var game gameVersion
	if err := profile.catalogRequest(ctx, "/api/launcher/game/config", &game); err != nil {
		return gameVersion{}, err
	}
	if game.Exe != profile.gameName || game.Version == "" || game.Basis == "" {
		return gameVersion{}, errors.New("悠星版本信息不完整")
	}
	return game, nil
}

func (profile regionProfile) latestRelease(ctx context.Context) (release, error) {
	game, err := profile.latestGame(ctx)
	if err != nil {
		return release{}, err
	}
	if profile.id == regionBili {
		m, source, err := profile.biliManifest(ctx, game.Version, game.Basis)
		return release{profile, m, source, biliCDNs}, err
	}
	var links struct {
		Primary string `json:"primary_cdn"`
		Backup  string `json:"back_up_cdn"`
	}
	if err := profile.catalogRequest(ctx, "/api/launcher/advanced/game/download/cdn", &links); err != nil {
		return release{}, err
	}
	m, source, err := profile.officialManifest(ctx, game.Version, game.Basis)
	if err != nil {
		return release{}, err
	}
	if source == "" || (links.Primary == "" && links.Backup == "") {
		return release{}, errors.New("悠星下载源信息不完整")
	}
	return release{profile, m, source, []string{links.Primary, links.Backup}}, nil
}

func (profile regionProfile) officialManifest(ctx context.Context, version, basis string) (manifest, string, error) {
	if profile.id == regionBili {
		return profile.biliManifest(ctx, version, basis)
	}
	var lookup struct{ URL string }
	query := url.Values{"version": {version}, "file_path": {basis}}
	if err := profile.catalogRequest(ctx, "/api/launcher/game/config/json?"+query.Encode(), &lookup); err != nil {
		return manifest{}, "", err
	}
	var catalog struct {
		Source string     `json:"source"`
		Files  []gameFile `json:"file"`
	}
	u, err := url.Parse(lookup.URL)
	if err != nil {
		return manifest{}, "", err
	}
	query = u.Query()
	query.Set("nocache", strconv.FormatInt(time.Now().UnixMilli(), 10))
	u.RawQuery = query.Encode()
	err = getJSON(ctx, u.String(), "", &catalog)
	if err != nil && ctx.Err() == nil && len(profile.images) >= 2 && u.Host == profile.images[0] {
		u.Host = profile.images[1]
		err = getJSON(ctx, u.String(), "", &catalog)
	}
	if err != nil {
		return manifest{}, "", err
	}
	m := manifest{Name: profile.tag, Version: version, Basis: basis, Files: catalog.Files}
	if err := m.validate(profile); err != nil {
		return manifest{}, "", err
	}
	return m, strings.Trim(catalog.Source, "/"), nil
}

func tempFile(root *os.Root, target string) (*os.File, string, error) {
	dir := filepath.Dir(target)
	if err := root.MkdirAll(dir, 0755); err != nil {
		return nil, "", err
	}
	name := filepath.Join(dir, ".camp-"+rand.Text()+".tmp")
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	return file, name, err
}

// Directory entries live only as long as this install and never cross roots.
type downloadBatch struct {
	root *os.Root
	dirs sync.Map
}

func (b *downloadBatch) withParent(name string, op func() error) error {
	dir := filepath.Dir(name)
	if _, ready := b.dirs.Load(dir); ready {
		// A user or cleanup task may have removed the directory since the
		// last file. Retry the rooted operation once after recreating it.
		if err := op(); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		b.dirs.Delete(dir)
	}
	if err := b.root.MkdirAll(dir, 0755); err != nil {
		return err
	}
	b.dirs.Store(dir, true)
	return op()
}

type downloadWorker struct {
	batch    *downloadBatch
	verifier fileVerifier
}

func (w *downloadWorker) download(ctx context.Context, r release, f gameFile, rate *downloadRate) (bool, error) {
	var transferred int64
	var err error
	var attempts []error
	for i, cdn := range r.cdns {
		if cdn == "" {
			continue
		}
		u, parseErr := url.Parse(cdn)
		if parseErr != nil {
			err = evidence.Capture(parseErr)
			attempts = append(attempts, err)
			continue
		}
		u.Path = "/" + r.source + "/" + f.name()
		var n int64
		if rate != nil {
			if i == 0 {
				rate.sources.Or(1)
			} else {
				rate.sources.Or(2)
				rate.retries.Add(1)
			}
		}
		if err != nil {
			evidence.Note(ctx, evidence.Step{Phase: "download", Level: "WARN", Result: "retry", Detail: err.Error(), File: &evidence.File{Path: f.name()}, Metrics: map[string]int64{"attempt": int64(i + 1)}})
		}
		n, err = w.downloadFile(evidence.WithDownloadSource(ctx, i), u.String(), f, rate)
		if err != nil {
			attempts = append(attempts, evidence.WithFile(err, evidence.File{Path: f.name()}))
		}
		transferred += n
		if err == nil {
			return transferred > 0, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	if len(attempts) > 0 {
		err = errors.Join(attempts...)
	} else {
		err = evidence.Capture(errors.New("清单中没有下载地址"))
	}
	return transferred > 0, fmt.Errorf("下载 %s：%w", f.Path, err)
}

const downloadsDir = ".camp-stella-downloads"
const downloadManifest = downloadsDir + "/" + manifestName

func (f gameFile) partialName() string {
	return filepath.Join(downloadsDir, filepath.FromSlash(f.name())+"."+f.Hash+".part")
}

func (w *downloadWorker) downloadFile(ctx context.Context, raw string, f gameFile, rate *downloadRate) (int64, error) {
	var transferred int64
	root := w.batch.root
	target := filepath.FromSlash(f.name())
	name := f.partialName()
	var file *os.File
	opened := evidence.Span(ctx, "game", "write")
	err := w.batch.withParent(name, func() error {
		var err error
		file, err = root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0644)
		return err
	})
	if err != nil {
		opened(evidence.Step{Level: "ERROR", Result: "failed", Detail: "打开临时文件", File: &evidence.File{Path: f.name()}})
		openErr := evidence.WithFile(err, evidence.File{Path: f.name()})
		if errors.Is(err, syscall.Errno(32)) {
			return transferred, diagnosed{d.StageBusy, openErr}
		}
		if errors.Is(err, syscall.Errno(5)) {
			return transferred, diagnosed{d.StageDenied, openErr}
		}
		return transferred, openErr
	}
	opened(evidence.Step{Result: "ok", Detail: "打开临时文件"})
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return transferred, err
	}
	if info.Size() > 0 {
		evidence.Note(ctx, evidence.Step{Phase: "cache", Detail: "临时文件", Metrics: map[string]int64{"bytes": info.Size()}})
	}
	if info.Size() != f.Size {
		transferred, err = extendDownload(ctx, file, raw, f.Size, info.Size(), rate, w.verifier.buffer())
		if err != nil {
			file.Close()
			return transferred, err
		}
	}
	// Hash the actual staged file, including any prefix from an earlier run.
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return transferred, err
	}
	readback := evidence.Span(ctx, "game", "readback")
	ok, copyErr := w.verifier.matches(ctx, file, f)
	if err := errors.Join(copyErr, file.Close()); err != nil {
		readback(evidence.Step{Result: "failed", Level: "ERROR"})
		return transferred, evidence.WithFile(err, evidence.File{Path: f.name()})
	}
	if !ok {
		comparison := w.verifier.comparison(f)
		readback(evidence.Step{Level: "ERROR", Result: "failed", File: &comparison})
		cleanup := root.Remove(name)
		if cleanup != nil {
			evidence.Note(ctx, evidence.Step{Phase: "cleanup", Level: "WARN", Result: "failed", Detail: cleanup.Error()})
		} else {
			evidence.Note(ctx, evidence.Step{Phase: "cleanup", Result: "ok", Detail: "已清除损坏的临时文件"})
		}
		reason := fmt.Errorf("下载文件的 %s 校验值不匹配", f.checksumName())
		if w.verifier.size != f.Size {
			reason = errors.New("下载文件大小与清单不符")
		}
		return transferred, diagnosed{kindReadback, evidence.WithFile(reason, comparison)}
	}
	readback(evidence.Step{Result: "ok"})
	if err := ctx.Err(); err != nil {
		return transferred, err
	}
	return transferred, w.batch.withParent(target, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		replace := evidence.Span(ctx, "game", "replace")
		err := root.Rename(name, target)
		if err != nil {
			comparison := w.verifier.comparison(f)
			replace(evidence.Step{Level: "ERROR", Result: "failed", File: &comparison})
			err = evidence.WithFile(err, comparison)
		} else {
			replace(evidence.Step{Result: "ok"})
		}
		return replaceFailure(err, false)
	})
}

func extendDownload(ctx context.Context, file *os.File, raw string, size, offset int64, rate *downloadRate, buf []byte) (int64, error) {
	if offset > size {
		offset = 0
	}
	response, err := getFrom(evidence.WithClass(ctx, evidence.Download), raw, "", offset)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusPartialContent {
		if rate != nil {
			rate.resume.Or(1)
		}
		want := fmt.Sprintf("bytes %d-%d/%d", offset, size-1, size)
		if response.Header.Get("Content-Range") != want {
			return 0, diagnosed{kindRange, evidence.Status(errors.New("续传范围与游戏清单不匹配"), response.StatusCode)}
		}
	} else {
		if offset > 0 && rate != nil {
			rate.resume.Or(2)
		}
		offset = 0
		if err := file.Truncate(0); err != nil {
			return 0, err
		}
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	writer := downloadWriter{ctx, file, rate}
	n, err := io.CopyBuffer(writer, io.LimitReader(response.Body, size-offset+1), buf)
	if n > size-offset {
		lengthErr := evidence.WithFile(errors.New("下载响应超过清单中的文件大小"), evidence.File{ExpectedBytes: evidence.Size(size), ActualBytes: evidence.Size(n + offset)})
		if cleanupErr := file.Truncate(0); cleanupErr != nil {
			return n, errors.Join(lengthErr, evidence.Capture(cleanupErr))
		}
		return n, diagnosed{d.TransferNetwork, lengthErr}
	}
	if n != size-offset {
		if err == nil {
			err = fmt.Errorf("下载响应长度与清单不符：%w", io.ErrUnexpectedEOF)
		} else if errors.Is(err, io.ErrUnexpectedEOF) {
			err = fmt.Errorf("下载响应中途断开：%w", err)
		}
		err = evidence.WithFile(err, evidence.File{ExpectedBytes: evidence.Size(size), ActualBytes: evidence.Size(n + offset)})
		if errors.Is(err, io.ErrUnexpectedEOF) {
			err = diagnosed{d.TransferNetwork, err}
		}
	}
	return n, err
}

func (r release) install(ctx context.Context, root *os.Root, progress func(string, int, int)) error {
	return r.installFiles(ctx, root, r.Files, &downloadRate{}, progress)
}

func (r release) installFiles(ctx context.Context, root *os.Root, files []gameFile, rate *downloadRate, progress func(string, int, int)) error {
	_, err := r.installWithStats(ctx, root, files, rate, progress)
	return err
}

type repairStats struct {
	CheckedFiles, DownloadedFiles int
	DownloadedBytes               int64
}

func (r release) installWithStats(ctx context.Context, root *os.Root, files []gameFile, rate *downloadRate, progress func(string, int, int)) (repairStats, error) {
	var stats repairStats
	evidence.Phase(ctx, "game", "scan")
	start := rate.bytes.Load()
	damaged, err := findDamaged(ctx, root, files, true, func(done, total int) {
		progress("正在校验文件", done, total)
	})
	if err != nil {
		return stats, err
	}
	stats.CheckedFiles = len(files)
	evidence.Phase(ctx, "game", "download")
	started := time.Now()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	jobs := make(chan gameFile)
	var workers sync.WaitGroup
	batch := downloadBatch{root: root}
	var progressMu sync.Mutex
	var failures []error
	var done int
	if len(damaged) != 0 {
		progress("正在下载并校验文件", 0, len(damaged))
	}
	for range min(len(damaged), 8) {
		workers.Go(func() {
			defer evidence.Guard(ctx)
			w := downloadWorker{batch: &batch}
			for f := range jobs {
				if ctx.Err() != nil {
					return
				}
				transferred, err := w.download(ctx, r, f, rate)
				if err != nil {
					if !evidence.IsCanceled(err) {
						progressMu.Lock()
						failures = append(failures, err)
						progressMu.Unlock()
					}
					cancel(err)
					return
				}
				progressMu.Lock()
				if transferred {
					stats.DownloadedFiles++
				}
				done++
				progress("正在下载并校验文件", done, len(damaged))
				progressMu.Unlock()
			}
		})
	}
send:
	for _, f := range damaged {
		select {
		case <-ctx.Done():
			break send
		case jobs <- f:
		}
	}
	close(jobs)
	workers.Wait()
	stats.DownloadedBytes = rate.bytes.Load() - start
	evidence.Note(ctx, evidence.Step{Phase: "download", Metrics: map[string]int64{"bytes": stats.DownloadedBytes, "written": int64(stats.DownloadedFiles), "bytes_sec": int64(float64(stats.DownloadedBytes) / max(time.Since(started).Seconds(), 0.001))}})
	if len(failures) > 1 {
		return stats, errors.Join(failures...)
	}
	if err := context.Cause(ctx); err != nil {
		return stats, err
	}
	if r.profile.id == regionBili {
		local, err := r.profile.localManifest(root)
		if err != nil {
			return stats, err
		}
		if local.Version != r.Version {
			return stats, errors.New("B服安装版本与清单不符")
		}
		return stats, r.manifest.save(root, manifestName)
	}
	config := gameConfig{Tag: r.profile.tag, Name: r.profile.gameName, Version: r.Version}
	if r.profile.id == regionTW {
		config.Params, config.UninstallScript = &[]string{}, new(string)
	}
	config.VC = config.checksum()
	if err := r.manifest.save(root, manifestName); err != nil {
		return stats, err
	}
	return stats, writeMetadata(root, configName, config)
}

func (m manifest) save(root *os.Root, name string) error {
	m.VC = validationCode(m.Name, m.Version, m.Basis)
	for i, f := range m.Files {
		m.Files[i].VC = validationCode(f.Path, f.Hash, strconv.FormatInt(f.Size, 10))
	}
	return writeMetadata(root, name, m)
}

func writeMetadata(root *os.Root, target string, data any) error {
	file, name, err := tempFile(root, target)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	encodeErr := json.NewEncoder(file).Encode(data)
	if err := errors.Join(encodeErr, file.Close()); err != nil {
		return err
	}
	return root.Rename(name, target)
}
