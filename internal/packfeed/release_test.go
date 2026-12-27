package packfeed

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
)

func TestReleaseBoundary(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pack := func(s string) Pack { h := strings.Repeat(s, 64); return Pack{SHA256: h, Size: 1, Parts: []string{h}} }
	r := Release{Schema: 1, Region: "CN", Game: "3.0.0", Client: "2.9.0", Revision: 1, Res: "123", Catalog: strings.Repeat("e", 64), ServerRevision: 99, Resources: pack("a"), Runtime: pack("b")}
	raw, err := r.Sign(key)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Verify(raw, pub)
	if err != nil || v.Filename() != "base-cn-3.0.0-2.9.0-r1.json" {
		t.Fatal(v, err)
	}
	for name, mutate := range map[string]func(*Release){
		"unsafe path":         func(q *Release) { q.Game = "../3.0.0" },
		"non-version":         func(q *Release) { q.Client = "latest" },
		"wrong schema":        func(q *Release) { q.Schema++ },
		"unknown region":      func(q *Release) { q.Region = "TW" },
		"bad revision":        func(q *Release) { q.Revision = 0 },
		"negative diff":       func(q *Release) { q.Diff = -1 },
		"oversized runtime":   func(q *Release) { q.Runtime.Size = 257 << 20 },
		"identical inputs":    func(q *Release) { q.Resources = q.Runtime },
		"absent parts":        func(q *Release) { q.Resources.Parts = nil },
		"inconsistent size":   func(q *Release) { q.Resources.Size = ChunkSize + 1 },
		"substituted runtime": func(q *Release) { q.Runtime.SHA256 = q.Resources.SHA256 },
	} {
		t.Run(name, func(t *testing.T) {
			q := r
			mutate(&q)
			if _, err := q.Sign(key); err == nil {
				t.Fatal("accepted incompatible input")
			}
		})
	}
	var e envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	reject := func() {
		t.Helper()
		data, _ := json.Marshal(e)
		if _, err := Verify(data, pub); err == nil {
			t.Fatal("accepted invalid signature or payload")
		}
	}
	e.Signature = ed25519.Sign(key, e.Payload)
	reject()
	e.Payload = []byte(strings.Replace(string(e.Payload), `"diff_no":0,`, "", 1))
	e.Signature = ed25519.Sign(key, append([]byte(domain), e.Payload...))
	reject()
	if _, err := Verify(raw, nil); err == nil {
		t.Fatal("accepted missing key")
	}
}
