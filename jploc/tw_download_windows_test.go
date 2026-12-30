// SPDX-License-Identifier: MIT

package jploc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTWOnlineInstallAndResume(t *testing.T) {
	s, pack := twFixture(t)
	payload, e := os.ReadFile(pack)
	must(t, e)
	var requests atomic.Int32
	var corrupt atomic.Bool
	corrupt.Store(true)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/packages/"+s.lock.SHA256+".part0" || r.Method != "GET" || r.URL.RawQuery != "" {
			t.Errorf("unexpected package request %s", r.URL)
			w.WriteHeader(404)
			return
		}
		b := bytes.Clone(payload)
		if corrupt.Load() {
			b[len(b)-1] ^= 1
		}
		_, _ = w.Write(b)
	}))
	defer host.Close()
	s.m.RemoteClient.BaseURL = host.URL
	// A bad manifest, a cancelled install or a foreign client never requests
	// any bytes. Nothing touches this player's files after failed verification.
	if _, err := s.installOnline(t.Context(), nil); err == nil {
		t.Fatal("accepted missing part hashes")
	}
	s.lock.Parts = []string{s.lock.SHA256}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.installOnline(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	put(t, s.dir, twTestFont, "mismatched")
	if _, err := s.installOnline(t.Context(), nil); err == nil || requests.Load() != 0 {
		t.Fatal("no local preflight", err)
	}
	put(t, s.dir, twTestFont, "immutable")
	if _, err := s.installOnline(t.Context(), nil); err == nil || requests.Load() != 3 {
		t.Fatal("bad chunk must fail after three attempts", err)
	}
	twAssert(t, s, false)
	corrupt.Store(false)
	result, err := s.installOnline(t.Context(), nil)
	must(t, err)
	if !result.Installed() || result.Changed != 3 || requests.Load() != 4 {
		t.Fatal(result, requests.Load())
	}
	twAssert(t, s, true)
	_, err = s.run(t.Context(), "restore", "")
	must(t, err)
	result, err = s.installOnline(t.Context(), nil)
	must(t, err)
	if !result.Installed() || requests.Load() != 4 {
		t.Fatal("did not reuse verified local cache")
	}
	_, err = s.run(t.Context(), "restore", "")
	must(t, err)
	twAssert(t, s, false)
	// An interrupted download can resume from verified chunks alone.
	folder := s.m.path("packages", s.lock.SHA256)
	cached := filepath.Join(folder, s.lock.Review.ID+".twp")
	must(t, os.Rename(cached, cached+".0.chunk"))
	result, err = s.installOnline(t.Context(), nil)
	must(t, err)
	if !result.Installed() || requests.Load() != 4 {
		t.Fatal("did not resume from chunk")
	}
}

func TestTWEmbeddedReviewAndParts(t *testing.T) {
	lock, err := reviewedTW()
	must(t, err)
	if int64(len(lock.Parts)) != (lock.Size+adaptiveChunk-1)/adaptiveChunk {
		t.Fatal("unexpected parts")
	}
	for _, part := range lock.Parts {
		if !digest.MatchString(part) {
			t.Fatal("bad digest")
		}
	}
}

func TestTWUnityReplayGoldenAndBounds(t *testing.T) {
	// A literal, a match and five trailing literals. The dictionary block
	// comes from the local file. The recipe contains only lengths and offsets.
	hdr := append([]byte("UnityFS\x00"), make([]byte, 56)...)
	src := []byte("abcdefghabcdefgh12345")
	layout := []byte{0x84, 8, 0, 0x50}
	desired := append(bytes.Clone(hdr), 0x84)
	desired = append(desired, src[:8]...)
	desired = append(desired, 8, 0, 0x50)
	desired = append(desired, src[16:]...)
	var out bytes.Buffer
	ints := func(seq ...int) {
		for _, n := range seq {
			must(t, binary.Write(&out, binary.LittleEndian, uint32(n)))
		}
	}
	out.WriteString("TWU2")
	ints(1, 0, len(src), len(src))
	prog := append([]byte("TWD1"), twOp(0, 0, uint32(len(src)), "")...)
	ints(len(src), len(src), len(prog))
	out.Write(prog)
	ints(len(hdr))
	out.Write(hdr)
	out.WriteByte(2)
	ints(len(src), len(layout))
	out.Write(layout)
	rec := twRecord{OriginalSize: int64(len(src)), File: File{PatchedSize: int64(len(desired))}}
	data := out.Bytes()
	replay := func(b []byte) error {
		r, e := twUnityReplay(bytes.NewReader(src), b, rec)
		if e != nil {
			return e
		}
		got, e := io.ReadAll(r)
		must(t, e)
		if !bytes.Equal(got, desired) {
			t.Fatal("unexpected reconstructed file")
		}
		return nil
	}
	must(t, replay(data))
	for i := range data {
		if replay(data[:i]) == nil {
			t.Fatalf("accepted truncated recipe at %d", i)
		}
	}
	for _, i := range []int{0, 4, 8, 12, 16, 20, 24, 28, len(data) - 4, len(data) - 2} {
		bad := bytes.Clone(data)
		bad[i] = 255
		if replay(bad) == nil {
			t.Fatalf("accepted malformed recipe at %d", i)
		}
	}
	for _, test := range []struct{ l, b []byte }{{[]byte{0xf0, 255}, nil}, {[]byte{0x04, 0, 0, 0}, src}, {[]byte{0x1f, 1, 0, 255}, src}, {[]byte{0x00}, src}} {
		if restoreTWLZ4(&out, test.l, test.b) == nil {
			t.Fatal("invalid layout accepted")
		}
	}
	var ext bytes.Buffer
	must(t, restoreTWLZ4(&ext, []byte{0xf0, 255, 1}, []byte(strings.Repeat("z", 271))))
	if ext.Len() != 274 {
		t.Fatal(ext.Len())
	}
}
