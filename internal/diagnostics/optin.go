// SPDX-License-Identifier: MIT
package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// A zero-byte claim lives in this installation's data directory. Nothing
// about this flag identifies a device or goes over the wire.
const sampleMarker = "noyabox-hardware-counted"

type samplePayload struct {
	CPU     string `json:"cpu"`
	Day     int64  `json:"day"`
	GPU     string `json:"gpu"`
	Nonce   string `json:"nonce"`
	Policy  int    `json:"policy"`
	RAM     int    `json:"ram"`
	Release string `json:"release"`
	VRAM    int    `json:"vram"`
}

func memoryBand(value any, limits ...int) int {
	var mib int
	switch n := value.(type) {
	case int:
		mib = n
	case uint64:
		if n > 16777216 {
			return 0
		}
		mib = int(n)
	}
	if mib <= 0 || mib > 16777216 {
		return 0
	}
	for i, upper := range limits {
		if mib <= upper*1024 {
			return i + 1
		}
	}
	return len(limits) + 1
}

// Project to closed labels before serialization. An unknown model, driver,
// fallback text or ambiguous adapter cannot become an arbitrary label.
func projectSample(v object) samplePayload {
	var p samplePayload
	cpu, _ := v["cpu"].(object)
	name, _ := cpu["model"].(string)
	if models["cpu"][name] != "" {
		for _, family := range []string{"Intel Core i3", "Intel Core i5", "Intel Core i7", "Intel Core i9", "Intel Core Ultra", "AMD Ryzen 3", "AMD Ryzen 5", "AMD Ryzen 7", "AMD Ryzen 9", "AMD Ryzen AI"} {
			if strings.HasPrefix(name, family+" ") || strings.HasPrefix(name, family+"-") {
				p.CPU = family
				break
			}
		}
	}
	p.RAM = memoryBand(v["ram_mib"], 8, 16, 32, 64)
	cards, _ := v["gpus"].([]object)
	i, ok := v["render_slot"].(int)
	if !ok && len(cards) == 1 && v["gpu_scan"] == "complete" {
		i, ok = 0, true
	}
	if ok && i >= 0 && i < len(cards) {
		card := cards[i]
		vendor, _ := card["vendor"].(string)
		name, _ := card["model"].(string)
		switch vendor {
		case "intel", "nvidia", "amd", "qualcomm":
			p.GPU = models[vendor][name]
		}
		p.VRAM = memoryBand(card["dedicated_mib"], 2, 4, 8, 12, 16)
	}
	return p
}

// Called under the manager lock, only after both opt-in writes succeed.
// Claim before the first network attempt, including across concurrent opens.
// A crash or withdrawn choice may lose a sample, never generate another.
func (m *Manager) startSample() {
	if m.collect == nil || m.ctx.Err() != nil || !m.on {
		return
	}
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		return
	}
	defer root.Close()
	f, err := root.OpenFile(sampleMarker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil || f.Close() != nil {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.stopSample = cancel
	done := make(chan struct{})
	m.sampleDone = done
	go func() {
		defer close(done)
		defer cancel()
		m.sendSample(ctx, 30*time.Second, 5*time.Minute)
	}()
}

// In-memory only. A retry reuses these exact bytes. Never retry on startup.
func (m *Manager) sendSample(ctx context.Context, delays ...time.Duration) {
	if ctx.Err() != nil {
		return
	}
	out := make(chan samplePayload, 1)
	go func() { out <- projectSample(m.collect()) }()
	var p samplePayload
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Second):
		return
	case p = <-out:
	}
	if p == (samplePayload{}) {
		return
	}
	var nonce [32]byte
	rand.Read(nonce[:])
	p.Nonce = hex.EncodeToString(nonce[:])
	p.Day = time.Now().Unix() / day
	p.Policy, p.Release = grantPolicy, m.release
	body, err := json.Marshal(p)
	if err != nil || len(body) > 256 {
		return
	}
	for attempt := 0; ctx.Err() == nil; attempt++ {
		_, code := m.request(ctx, "hardware", "", "", body)
		if attempt >= len(delays) || (code != 0 && code != 429 && code < 500) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delays[attempt]):
		}
	}
}
