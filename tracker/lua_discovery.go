package tracker

import (
	"bytes"
	"slices"
)

func (l *luaReader) scan(regions []memoryRegion, patterns [][]byte, hit func(uint64, int) bool) {
	scanMemory(l.ctx, l.mem, regions, patterns, hit)
}

func (l *luaReader) objects(names []string, regions []memoryRegion) map[string][]uint64 {
	patterns := make([][]byte, len(names))
	for i, name := range names {
		patterns[i] = []byte(name)
	}
	result := map[string][]uint64{}
	l.scan(regions, patterns, func(hit uint64, i int) bool {
		if hit < 24 {
			return true
		}
		addr := hit - 24
		h, err := l.bytes(addr, 24)
		if err != nil || h[8] != 4 || int(h[11]) != len(patterns[i]) {
			return true
		}
		raw, err := l.bytes(hit, len(patterns[i])+1)
		if err == nil && raw[len(raw)-1] == 0 && bytes.Equal(raw[:len(raw)-1], patterns[i]) && !slices.Contains(result[names[i]], addr) {
			result[names[i]] = append(result[names[i]], addr)
		}
		return true
	})
	return result
}

func (l *luaReader) keyNodes(objects []uint64, regions []memoryRegion, shortOnly bool) []uint64 {
	var nodes []uint64
	for _, obj := range objects {
		l.scan(regions, [][]byte{luaPointer(obj)}, func(ref uint64, _ int) bool {
			if ref < 16 || ref%8 != 0 {
				return true
			}
			k, err := l.value(ref)
			if err == nil && k.isString() && (!shortOnly || k.tag == luaShort) {
				nodes = append(nodes, ref-16)
			}
			return true
		})
	}
	return nodes
}

func (l *luaReader) fieldTables(names []string, valid func(string, uint64) bool) map[string]uint64 {
	regions := heapRegions(l.mem.Regions())
	objects := l.objects(names, regions)
	var patterns [][]byte
	var fields []string
	for _, name := range names {
		if a := objects[name]; len(a) > 0 {
			patterns = append(patterns, luaPointer(a[0]))
			fields = append(fields, name)
		}
	}
	result := map[string]uint64{}
	checked := map[string]map[uint64]bool{}
	l.scan(regions, patterns, func(ref uint64, i int) bool {
		field := fields[i]
		if ref < 16 || ref%8 != 0 || result[field] != 0 {
			return true
		}
		k, err := l.value(ref)
		if err != nil || !k.isString() || k.bits != little.Uint64(patterns[i]) {
			return true
		}
		v, err := l.value(ref - 16)
		if err != nil || v.table() == 0 {
			return true
		}
		if checked[field] == nil {
			checked[field] = map[uint64]bool{}
		}
		if !checked[field][v.bits] {
			checked[field][v.bits] = true
			if valid(field, v.bits) {
				result[field] = v.bits
			}
		}
		return len(result) < len(fields)
	})
	return result
}

func (l *luaReader) visitHeaders(regions []memoryRegion, player bool, visit func(luaHeader)) {
	chunk := uint64(scanChunk)
	if player {
		chunk = 1 << 20
	}
	for _, r := range regions {
		for off := uint64(0); off < r.Size; off += chunk {
			if l.ctx.Err() != nil {
				return
			}
			// Each start belongs to one chunk; look ahead for headers crossing its end.
			take := chunk + 48
			b, err := l.bytes(r.Base+off, int(min(take, r.Size-off)))
			if err != nil {
				continue
			}
			for pos := int((-(r.Base + off)) % 8); uint64(pos) < chunk && pos+32 <= len(b); pos += 8 {
				if b[pos+8] != 5 || b[pos+11] > 24 {
					continue
				}
				h := luaHeader{addr: r.Base + off + uint64(pos), nodes: little.Uint64(b[pos+24:]), arraySize: int(little.Uint32(b[pos+12:])), nodeCount: 1 << b[pos+11]}
				if player && (pos+48 > len(b) || b[pos+11] > 16 || h.arraySize+h.nodeCount > maxLuaEntries) {
					continue
				}
				visit(h)
			}
		}
	}
}

func (l *luaReader) tableHeaders() []luaHeader {
	s := l.session
	s.headerMu.Lock()
	defer s.headerMu.Unlock()
	if s.headers != nil {
		return s.headers
	}
	headers := []luaHeader{}
	collect := func(h luaHeader) { headers = append(headers, h) }
	all := l.mem.Regions()
	heap := heapRegions(all)
	l.visitHeaders(heap, false, collect)
	if len(headers) == 0 && len(heap) < len(all) {
		l.visitHeaders(all, false, collect)
	}
	if l.ctx.Err() == nil {
		s.headers = headers
	}
	return headers
}

func (h luaHeader) owns(node uint64) bool {
	return node >= h.nodes && (node-h.nodes)%32 == 0 && (node-h.nodes)/32 < uint64(h.nodeCount)
}
