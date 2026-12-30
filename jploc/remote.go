package jploc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type ProgressEvent struct {
	Phase                 string
	Current, Total        int
	BytesDone, BytesTotal int64
	Message               string
}
type RemoteClient struct {
	Profile    *Profile
	BaseURL    string
	HTTPClient *http.Client
	Workers    int
	RateLimit  func(context.Context, int) error
	Progress   func(ProgressEvent)
}

func (c RemoteClient) withProfile(profile Profile) RemoteClient {
	if c.Profile == nil {
		c.Profile = &profile
	}
	return c
}

func (c RemoteClient) releaseBaseURL() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return profileOrJP(c.Profile).DefaultBaseURL
}

func (c RemoteClient) resolve(ref string) (string, error) {
	u, e := url.Parse(strings.TrimRight(c.releaseBaseURL(), "/") + "/")
	if e != nil {
		return "", e
	}
	origin := *u
	u, e = u.Parse(ref)
	if e != nil {
		return "", e
	}
	if u.User != nil || !strings.EqualFold(origin.Host, u.Host) || origin.Scheme != u.Scheme || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("invalid release URL")
	}
	return u.String(), nil
}
func (c RemoteClient) client(timeout time.Duration) *http.Client {
	client := http.Client{Timeout: timeout}
	if c.HTTPClient != nil {
		client = *c.HTTPClient
	}
	previous := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if _, err := c.resolve(req.URL.String()); err != nil {
			return err
		}
		if previous != nil {
			return previous(req, via)
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &client
}
func (c RemoteClient) Latest(ctx context.Context) (l Latest, err error) {
	u, e := c.resolve("/v1/latest.json")
	if e != nil {
		return l, e
	}
	b, e := fetchMetadata(ctx, c.client(20*time.Second), u)
	if e != nil {
		return l, e
	}
	e = json.Unmarshal(b, &l)
	if e == nil && (l.SchemaVersion != 1 || !validSegment(l.ReleaseID)) {
		e = errors.New("invalid latest release")
	}
	return l, e
}
func (c RemoteClient) Load(ctx context.Context) (Release, error) {
	l, e := c.Latest(ctx)
	if e != nil {
		return Release{}, e
	}
	ref := l.ManifestURL
	if ref == "" {
		ref = "/v1/releases/" + url.PathEscape(l.ReleaseID) + "/manifest.json"
	}
	u, e := c.resolve(ref)
	if e != nil {
		return Release{}, e
	}
	b, e := fetchMetadata(ctx, c.client(20*time.Second), u)
	if e != nil {
		return Release{}, e
	}
	m, e := decodeManifestFor(bytes.NewReader(b), profileOrJP(c.Profile))
	if e != nil {
		return Release{}, e
	}
	if l.ResVer != "" && l.ResVer != m.ResVer || l.GameVersion != "" && l.GameVersion != m.GameVersion || l.ServerRevision != 0 && l.ServerRevision != m.ServerRevision {
		return Release{}, errors.New("latest and manifest versions disagree")
	}
	ref = l.BlobsBaseURL
	if ref == "" {
		ref = "/blobs"
	}
	u, e = c.resolve(ref)
	return Release{l.ReleaseID, m, u}, e
}

type limitedReader struct {
	io.Reader
	ctx   context.Context
	limit func(context.Context, int) error
}

func (r limitedReader) Read(b []byte) (int, error) {
	n, e := r.Reader.Read(b)
	if n > 0 && r.limit != nil {
		if err := r.limit(r.ctx, n); err != nil {
			return 0, err
		}
	}
	return n, e
}
func (c RemoteClient) download(ctx context.Context, data, base string, f File) error {
	dest := blobPathFor(data, profileOrJP(c.Profile).Namespace, f.PatchedSHA256)
	if h, _ := fileHash(dest); h == f.PatchedSHA256 {
		return nil
	}
	if e := os.MkdirAll(filepath.Dir(dest), 0755); e != nil {
		return e
	}
	part := dest + ".part"
	tag := part + ".etag"
	base, err := c.resolve(base)
	if err != nil {
		return err
	}
	client := c.client(10 * time.Minute)
	for attempt := 0; attempt < 2; attempt++ {
		var offset int64
		if s, e := os.Stat(part); e == nil {
			offset = s.Size()
		}
		if offset >= f.PatchedSize {
			if h, _ := fileHash(part); h == f.PatchedSHA256 {
				os.Remove(tag)
				return os.Rename(part, dest)
			}
			offset = 0
		}
		req, e := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/"+f.PatchedSHA256, nil)
		if e != nil {
			return e
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			if t, e := os.ReadFile(tag); e == nil {
				req.Header.Set("If-Range", string(t))
			}
		}
		resp, e := evidence.Do(client, req, evidence.Patches)
		if e != nil {
			return e
		}
		flags := os.O_CREATE | os.O_WRONLY
		switch resp.StatusCode {
		case 200:
			flags |= os.O_TRUNC
		case 206:
			want := fmt.Sprintf("bytes %d-%d/%d", offset, f.PatchedSize-1, f.PatchedSize)
			if resp.Header.Get("Content-Range") != want {
				resp.Body.Close()
				return fmt.Errorf("invalid Content-Range, expected %s", want)
			}
			flags |= os.O_APPEND
		case 416:
			resp.Body.Close()
			if e = os.Remove(part); e != nil && !os.IsNotExist(e) {
				return e
			}
			os.Remove(tag)
			continue
		default:
			resp.Body.Close()
			return evidence.WithFile(evidence.Status(fmt.Errorf("资源下载失败 HTTP %d", resp.StatusCode), resp.StatusCode), evidence.File{Path: f.Path})
		}
		out, e := os.OpenFile(part, flags, 0600)
		if e != nil {
			resp.Body.Close()
			return e
		}
		if et := resp.Header.Get("ETag"); et != "" {
			e = os.WriteFile(tag, []byte(et), 0600)
		} else {
			os.Remove(tag)
		}
		if e == nil {
			_, e = io.Copy(out, io.LimitReader(limitedReader{resp.Body, ctx, c.RateLimit}, f.PatchedSize+1))
		}
		e = errors.Join(e, out.Close(), resp.Body.Close())
		if e != nil {
			return e
		}
		s, e := os.Stat(part)
		if e != nil {
			return e
		}
		h, e := fileHash(part)
		if e != nil {
			return e
		}
		if s.Size() != f.PatchedSize || h != f.PatchedSHA256 {
			os.Remove(part)
			os.Remove(tag)
			file := evidence.SHA(f.Path, f.PatchedSHA256, h)
			file.ExpectedBytes = evidence.Size(f.PatchedSize)
			file.ActualBytes = evidence.Size(s.Size())
			return evidence.WithFile(errors.New("资源 SHA-256 或大小不匹配"), file)
		}
		os.Remove(tag)
		return os.Rename(part, dest)
	}
	return errors.New("blob range restart failed")
}

var cacheMu sync.Mutex

func (c RemoteClient) Cache(ctx context.Context, data string, r Release, files []File) error {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	seen := map[string]bool{}
	jobs := make(chan File, len(files))
	ev := ProgressEvent{Phase: "download"}
	for _, f := range files {
		if !digest.MatchString(f.PatchedSHA256) || f.PatchedSize < 0 {
			return errors.New("invalid blob")
		}
		if !seen[f.PatchedSHA256] {
			seen[f.PatchedSHA256] = true
			jobs <- f
			ev.Total++
			ev.BytesTotal += f.PatchedSize
		}
	}
	close(jobs)
	n := c.Workers
	if n <= 0 {
		n = 4
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	for range min(n, len(jobs)) {
		wg.Go(func() {
			for f := range jobs {
				if ctx.Err() != nil {
					return
				}
				e := c.download(ctx, data, r.BlobsBaseURL, f)
				mu.Lock()
				if e != nil {
					if first == nil {
						first = e
						cancel()
					}
					mu.Unlock()
					return
				}
				ev.Current++
				ev.BytesDone += f.PatchedSize
				ev.Message = f.Path
				if c.Progress != nil {
					c.Progress(ev)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if first != nil {
		return first
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.cacheManifestFor(data, profileOrJP(c.Profile).Namespace, profileOrJP(c.Profile))
}
