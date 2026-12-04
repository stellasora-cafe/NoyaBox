package tracker

import (
	"bytes"
	"context"
	"encoding/binary"
	"sort"
	"sync"
)

const scanChunk = 4 << 20
const imageRegion = 0x1000000

type nativeGameReader struct{}

var _ gameReader = nativeGameReader{}

type gameProcessMemory interface {
	memoryReader
	Close() error
	CreationTime() (uint64, error)
}
type nativeGameSession struct {
	gameProcessMemory
	headerMu sync.Mutex
	headers  []luaHeader
}

func (s *nativeGameSession) reader(ctx context.Context) *luaReader {
	return &luaReader{ctx: ctx, mem: s.gameProcessMemory, session: s}
}

func heapRegions(regions []memoryRegion) []memoryRegion {
	var heap []memoryRegion
	for _, r := range regions {
		if r.Type&imageRegion == 0 {
			heap = append(heap, r)
		}
	}
	if len(heap) == 0 {
		return regions
	}
	return heap
}

func readable(regions []memoryRegion, addr, size uint64) bool {
	i := sort.Search(len(regions), func(i int) bool { return regions[i].Base > addr }) - 1
	if i < 0 {
		return false
	}
	offset := addr - regions[i].Base
	return offset < regions[i].Size && size <= regions[i].Size-offset
}

// scanMemory reads each chunk once for all patterns. A failed read breaks
// overlap continuity, so bytes on opposite sides of a gap never form a match.
func scanMemory(ctx context.Context, m memoryReader, regions []memoryRegion, patterns [][]byte, hit func(uint64, int) bool) error {
	longest := 0
	for _, p := range patterns {
		longest = max(longest, len(p))
	}
	if longest == 0 {
		return ctx.Err()
	}
	for _, r := range regions {
		capacity := int(min(uint64(scanChunk), r.Size))
		buf := make([]byte, capacity+longest-1)
		tail := 0
		for offset := uint64(0); offset < r.Size; {
			if err := ctx.Err(); err != nil {
				return err
			}
			n := int(min(uint64(scanChunk), r.Size-offset))
			data := buf[:tail+n]
			origin := r.Base + offset - uint64(tail)
			err := m.Read(r.Base+offset, data[tail:])
			offset += uint64(n)
			if err != nil {
				tail = 0
				continue
			}
			for i, p := range patterns {
				if len(p) == 0 {
					continue
				}
				for pos := 0; pos <= len(data)-len(p); {
					found := bytes.Index(data[pos:], p)
					if found < 0 {
						break
					}
					pos += found
					if !hit(origin+uint64(pos), i) {
						return ctx.Err()
					}
					pos++
				}
			}
			tail = min(longest-1, len(data))
			copy(buf, data[len(data)-tail:])
		}
	}
	return ctx.Err()
}

func luaPointer(addr uint64) []byte { return binary.LittleEndian.AppendUint64(nil, addr) }
