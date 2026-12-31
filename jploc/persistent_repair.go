package jploc

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type RepairPersistentOptions struct {
	Progress  func(string, int, int)
	RateLimit func(context.Context, int) error
}
type PersistentRepairResult struct {
	RepairedFiles, DiffOnlyRemaining, UnindexedRemaining []string
	BytesDownloaded                                      int64
}

type localResource struct {
	hash string
	size int64
}

// When a JP catalog is unavailable or behind, a missing installation
// record alone cannot distinguish a clean game from an external patch.
// Use the game's own checksums only to detect a mismatch, never as a
// source of permission to replace files.
func checkJPCore(dir string) (checked, mismatch bool) {
	manifest, err := unlinkedPath(dir, "Persistent_Store/ss_win.mani")
	if err != nil {
		return false, false
	}
	data, err := os.ReadFile(manifest)
	if err != nil {
		return false, false
	}
	index := localResources(data)
	checked = true
	for _, name := range []string{"Persistent_Store/Tables/data.arcx", "Persistent_Store/Scripts/lua.arcx"} {
		row := index[strings.ToLower(name)]
		if len(row.hash) != md5.Size*2 || row.size <= 0 {
			checked = false
			continue
		}
		path, err := unlinkedPath(dir, name)
		if err != nil {
			return false, true
		}
		f, err := os.Open(path)
		if err != nil {
			return false, true
		}
		h := md5.New()
		n, err := io.Copy(h, f)
		f.Close()
		if err != nil || n != row.size || !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), row.hash) {
			return false, true
		}
	}
	return checked, false
}

func localResources(data []byte) map[string]localResource {
	out := map[string]localResource{}
	for line := range strings.SplitSeq(string(data), "\n") {
		cols := strings.Split(strings.TrimSpace(line), "|")
		if len(cols) < 4 || !validSegment(cols[0]) {
			continue
		}
		n, e := strconv.ParseInt(cols[2], 10, 64)
		if e != nil || n < 0 {
			continue
		}
		var dirs []string
		switch cols[3] {
		case "@TAB":
			dirs = []string{"Tables"}
		case "@SCR":
			dirs = []string{"Scripts"}
		case "@VID":
			dirs = []string{"Videos"}
		case "@WWI":
			dirs = []string{"SoundBanks", "SoundBanks/Japanese"}
		default:
			if !digits.MatchString(cols[3]) {
				continue
			}
			dirs = []string{"AssetBundles"}
		}
		for _, d := range dirs {
			out[strings.ToLower(path.Join("Persistent_Store", d, cols[0]))] = localResource{cols[1], n}
		}
	}
	return out
}

type cdnResource struct{ hash, url string }

func (p ProbeClient) resourceIndex(ctx context.Context) (map[string][]cdnResource, error) {
	root := strings.TrimRight(p.UpstreamURL, "/")
	if root == "" {
		root = JPProfile().UpstreamURL
	}
	data, e := fetch(ctx, p.HTTPClient, root+"/meta/win.html")
	if e != nil {
		return nil, e
	}
	data, e = p.decrypt(data)
	if e != nil {
		return nil, e
	}
	index := map[string][]cdnResource{}
	e = walk(data, func(f field) error {
		if f.id != 1 {
			return errors.New("invalid ClientDiff")
		}
		m, e := message(f.data)
		if e != nil {
			return e
		}
		name, folder, hash := string(m[1].data), string(m[4].data), string(m[2].data)
		raw, e := hex.DecodeString(hash)
		if !validSegment(name) || !validSegment(folder) || m[3].number == 0 || e != nil || len(raw) != md5.Size {
			return nil
		}
		key := strings.ToLower(name)
		index[key] = append(index[key], cdnResource{hash, fmt.Sprintf("%s/res/win/%d/%s/%s", root, m[3].number, url.PathEscape(folder), url.PathEscape(name))})
		return nil
	})
	return index, e
}
func (p ProbeClient) repairResource(ctx context.Context, profile Profile, dir, dest string, remote cdnResource, local localResource, opts RepairPersistentOptions) (int64, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, remote.url, nil)
	if e != nil {
		return 0, e
	}
	client := http.Client{Timeout: 10 * time.Minute}
	if p.HTTPClient != nil {
		client = *p.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := evidence.Do(&client, req, evidence.Download)
	if e != nil {
		return 0, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("%s: %s", remote.url, resp.Status)
	}
	tmp, e := os.CreateTemp(filepath.Dir(dest), profile.StagePrefix+"cdn-*")
	if e != nil {
		return 0, e
	}
	defer os.Remove(tmp.Name())
	hash := md5.New()
	n, e := io.Copy(io.MultiWriter(tmp, hash), limitedReader{io.LimitReader(resp.Body, local.size+1), ctx, opts.RateLimit})
	e = errors.Join(e, tmp.Close())
	if e != nil {
		return n, e
	}
	if n != local.size || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), local.hash) {
		return n, fmt.Errorf("%s 下载大小或 MD5 校验失败", filepath.Base(dest))
	}
	if e = checkStoppedFor(dir, profile.Executable); e != nil {
		return n, e
	}
	if e = ctx.Err(); e != nil {
		return n, e
	}
	return n, replaceResource(tmp.Name(), dest)
}

func (m *Manager) RepairPersistentFromOfficialCDN(ctx context.Context, gameDir string, opts RepairPersistentOptions) (r *PersistentRepairResult, err error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	dir, e := m.effectiveProfile().gameRoot(gameDir)
	if e != nil {
		return nil, e
	}
	if e = checkStoppedFor(dir, m.effectiveProfile().Executable); e != nil {
		return nil, e
	}
	if e = m.recoverPending(dir); e != nil {
		return nil, e
	}
	s, e := m.inspect(dir)
	if e != nil {
		return nil, e
	}
	r = &PersistentRepairResult{}
	var paths []string
	for p, kind := range s.Files {
		if kind != "patched" || !strings.HasPrefix(strings.ToLower(p), "persistent_store/") {
			continue
		}
		if f, ok := s.State.Files[p]; ok {
			if _, e := m.verifiedBackup(dir, f); e == nil {
				continue
			}
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return r, nil
	}
	slices.Sort(paths)
	mani, e := unlinkedPath(dir, "Persistent_Store/ss_win.mani")
	if e != nil {
		return r, e
	}
	data, e := os.ReadFile(mani)
	if e != nil {
		return r, e
	}
	local := localResources(data)
	index, e := m.ProbeClient.resourceIndex(ctx)
	if e != nil {
		return r, e
	}
	defer func() {
		if len(r.RepairedFiles) > 0 {
			err = errors.Join(err, m.finishRepair(dir))
		}
	}()
	var failures []error
	for i, p := range paths {
		if e = ctx.Err(); e != nil {
			return r, e
		}
		l, lok := local[strings.ToLower(p)]
		entries := index[strings.ToLower(path.Base(p))]
		match := slices.IndexFunc(entries, func(entry cdnResource) bool { return strings.EqualFold(l.hash, entry.hash) })
		if !lok || len(entries) == 0 {
			r.UnindexedRemaining = append(r.UnindexedRemaining, p)
		} else if match < 0 {
			r.DiffOnlyRemaining = append(r.DiffOnlyRemaining, p)
		} else {
			dest, e := m.effectiveProfile().target(dir, p)
			if e != nil {
				return r, e
			}
			n, e := m.ProbeClient.repairResource(ctx, m.effectiveProfile(), dir, dest, entries[match], l, opts)
			r.BytesDownloaded += n
			if e != nil {
				failures = append(failures, fmt.Errorf("%s: %w", p, e))
			} else {
				r.RepairedFiles = append(r.RepairedFiles, p)
			}
		}
		if opts.Progress != nil {
			opts.Progress("正在修复热更资源", i+1, len(paths))
		}
	}
	return r, errors.Join(failures...)
}
