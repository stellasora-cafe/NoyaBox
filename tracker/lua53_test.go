package tracker

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type fixtureBlock struct {
	base uint64
	data []byte
	kind uint32
}
type fixtureMemory struct {
	blocks []fixtureBlock
	holes  []memoryRegion
	intern map[string]tValue
	closed bool
}

func newGameFixture() *fixtureMemory {
	return &fixtureMemory{
		blocks: []fixtureBlock{{base: 0x10000, data: make([]byte, 64)}, {base: 0x9000000, data: make([]byte, 64)}}, intern: map[string]tValue{},
	}
}

func (m *fixtureMemory) session() *nativeGameSession { return &nativeGameSession{gameProcessMemory: m} }
func (m *fixtureMemory) Close() error                { m.closed = true; return nil }
func (m *fixtureMemory) CreationTime() (uint64, error) {
	if m.closed {
		return 0, errors.New("closed")
	}
	return 0xfe000000aabbccdd, nil
}

func (m *fixtureMemory) Regions() []memoryRegion {
	out := make([]memoryRegion, len(m.blocks))
	for i, b := range m.blocks {
		out[i] = memoryRegion{Base: b.base, Size: uint64(len(b.data)), Type: b.kind}
	}
	return out
}

func (m *fixtureMemory) Read(addr uint64, dest []byte) error {
	for _, r := range m.holes {
		if addr < r.Base+r.Size && addr+uint64(len(dest)) > r.Base {
			return errors.New("partial page")
		}
	}
	for _, b := range m.blocks {
		if addr >= b.base && addr-b.base <= uint64(len(b.data)) && uint64(len(dest)) <= uint64(len(b.data))-(addr-b.base) {
			copy(dest, b.data[addr-b.base:])
			return nil
		}
	}
	return errors.New("unmapped")
}

func (m *fixtureMemory) alloc(block, n int) (uint64, []byte) {
	b := &m.blocks[block]
	pos := (len(b.data) + 7) &^ 7
	b.data = append(b.data, make([]byte, pos-len(b.data)+n)...)
	return b.base + uint64(pos), b.data[pos:]
}

func (m *fixtureMemory) raw(data []byte, long bool) tValue {
	addr, b := m.alloc(0, 24+len(data)+1)
	tag := int32(luaShort)
	b[8] = 4
	b[11] = byte(len(data))
	if long {
		tag = luaLong
		b[8] = 20
		little.PutUint64(b[16:], uint64(len(data)))
	}
	copy(b[24:], data)
	return tValue{addr, tag}
}

func (m *fixtureMemory) text(str string) tValue {
	if s, ok := m.intern[str]; ok {
		return s
	}
	s := m.raw([]byte(str), len(str) > 40)
	m.intern[str] = s
	return s
}

func writeFixtureValue(dst []byte, v tValue) {
	little.PutUint64(dst, v.bits)
	little.PutUint32(dst[8:], uint32(v.tag))
}

func (m *fixtureMemory) table(array []tValue, hash []luaSlot) tValue {
	arrayAddr, a := m.alloc(0, len(array)*16)
	for i, v := range array {
		writeFixtureValue(a[i*16:], v)
	}
	count, log := 1, 0
	for count < len(hash) {
		count *= 2
		log++
	}
	nodeAddr, nodes := m.alloc(0, count*32)
	for i, slot := range hash {
		writeFixtureValue(nodes[i*32:], slot.value)
		writeFixtureValue(nodes[i*32+16:], slot.key)
	}
	addr, h := m.alloc(1, 48)
	h[8], h[11] = 5, byte(log)
	little.PutUint32(h[12:], uint32(len(array)))
	little.PutUint64(h[16:], arrayAddr)
	little.PutUint64(h[24:], nodeAddr)
	return tValue{addr, luaTable}
}

type fixtureMap []luaPair
type fixtureList []any

func (m *fixtureMemory) val(x any) tValue {
	switch v := x.(type) {
	case nil:
		return tValue{}
	case int:
		return tValue{uint64(v), luaInt}
	case bool:
		if v {
			return tValue{1, luaBool}
		}
		return tValue{0, luaBool}
	case string:
		return m.text(v)
	case float64:
		return tValue{math.Float64bits(v), luaFloat}
	case tValue:
		return v
	case fixtureList:
		var a []tValue
		for _, e := range v {
			a = append(a, m.val(e))
		}
		return m.table(a, nil)
	case fixtureMap:
		var nodes []luaSlot
		for _, e := range v {
			nodes = append(nodes, luaSlot{m.val(e.key), m.val(e.value)})
		}
		return m.table(nil, nodes)
	default:
		panic("unhandled test value")
	}
}

func TestLuaScanBoundaryAndUnreadableChunk(t *testing.T) {
	m := newGameFixture()
	m.blocks = m.blocks[:1]
	m.blocks[0].data = make([]byte, 3*scanChunk+32)
	buf := m.blocks[0].data
	copy(buf[scanChunk-3:], "crossing")
	copy(buf[2*scanChunk-3:], "abc")
	copy(buf[3*scanChunk:], "def")
	base := m.blocks[0].base
	m.holes = []memoryRegion{{Base: base + 2*scanChunk + 8, Size: 16}}
	var hits []uint64
	err := scanMemory(t.Context(), m, m.Regions(), [][]byte{[]byte("crossing"), []byte("abcdef")}, func(a uint64, i int) bool { hits = append(hits, a); return true })
	if err != nil || !slices.Equal(hits, []uint64{base + scanChunk - 3}) {
		t.Fatalf("hits %x, err %v", hits, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = scanMemory(ctx, m, m.Regions(), [][]byte{[]byte("absent")}, func(uint64, int) bool { return true })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLuaValuesSparseCyclesAndLimits(t *testing.T) {
	m := newGameFixture()
	l := m.session().reader(t.Context())
	long := strings.Repeat("长", 100)
	truncated := m.raw([]byte{'x', 0xe6, 0xb0}, true)
	if text, err := l.str(truncated.bits); err != nil || text != "x�" {
		t.Fatalf("malformed UTF-8: %q %v", text, err)
	}
	v := m.val(fixtureList{-3, 1.25, math.NaN(), math.Inf(1), true, false, "短", long, tValue{8, 99}})
	got, err := l.decode(v, 0, nil)
	if err != nil || !reflect.DeepEqual(got, []any{int64(-3), 1.25, nil, nil, true, false, "短", long, nil}) {
		t.Fatalf("values %#v %v", got, err)
	}
	sparse := m.val(fixtureMap{{9, 4}, {3, 8}, {"other", 2}, {9, 1}})
	got, err = l.decode(sparse, 0, nil)
	if err != nil || !reflect.DeepEqual(got, luaObject{{int64(9), int64(1)}, {int64(3), int64(8)}, {"other", int64(2)}}) {
		t.Fatalf("sparse %#v %v", got, err)
	}
	dense := m.val(fixtureMap{{2, 11}, {1, 22}})
	got, err = l.decode(dense, 0, nil)
	if err != nil || !reflect.DeepEqual(got, []any{int64(22), int64(11)}) {
		t.Fatal(got, err)
	}
	root := m.val(fixtureList{1, 2, 3})
	h, _ := l.header(root.bits)
	block := m.blocks[0]
	writeFixtureValue(block.data[h.array-block.base:], root)
	m.holes = []memoryRegion{{Base: h.array + 16, Size: 16}}
	got, err = l.decode(root, 0, nil)
	if err != nil || !reflect.DeepEqual(got, luaObject{{int64(1), "<cycle>"}, {int64(3), int64(3)}}) {
		t.Fatal(got, err)
	}
	m.holes = nil
	got, err = l.decode(m.val(fixtureList{dense, dense}), 0, nil)
	if err != nil || !reflect.DeepEqual(got, []any{[]any{int64(22), int64(11)}, []any{int64(22), int64(11)}}) {
		t.Fatal(got, err)
	}
	tree := m.val(fixtureList{})
	for range 14 {
		tree = m.val(fixtureList{tree})
	}
	got, err = l.decode(tree, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 14 {
		got = got.([]any)[0]
	}
	if got != "<max-depth>" {
		t.Fatal(got)
	}
	head := m.blocks[1].data[tree.bits-m.blocks[1].base:]
	head[11] = 17
	if _, err = l.decode(tree, 0, nil); err == nil || err.Error() != "Lua table exceeds entry limit" {
		t.Fatal(err)
	}
	head[11] = 25
	if _, err = l.decode(tree, 0, nil); err == nil || err.Error() != "unreasonable Lua table size" {
		t.Fatal(err)
	}
}

func TestLuaDiscoveryDistantImageHeaders(t *testing.T) {
	m := newGameFixture()
	// Fill unused object header bytes with zero, then place the only table
	// header in a different, image-classified allocation, over 100 MiB away.
	m.blocks[1].kind = imageRegion
	m.val(fixtureMap{{"_probe", m.val(fixtureList{})}})
	s := m.session()
	l := s.reader(t.Context())
	obj := l.objects([]string{"_probe"}, m.Regions())["_probe"]
	nodes := l.keyNodes(obj, m.Regions(), true)
	if len(nodes) != 1 {
		t.Fatalf("nodes %x", nodes)
	}
	headers := l.tableHeaders()
	if len(headers) == 0 || !slices.ContainsFunc(headers, func(h luaHeader) bool { return h.owns(nodes[0]) && h.addr > nodes[0]+100<<20 }) {
		t.Fatalf("headers %+v", headers)
	}
	headers2 := s.reader(t.Context()).tableHeaders()
	if &headers2[0] != &headers[0] {
		t.Fatal("table headers were not cached per session")
	}
}

func TestLuaTableHeadersCrossChunkBoundary(t *testing.T) {
	m := newGameFixture()
	m.blocks[1].data = make([]byte, scanChunk+80)
	for _, pos := range []int{scanChunk - 24, scanChunk + 8} {
		m.blocks[1].data[pos+8] = 5
	}
	headers := m.session().reader(t.Context()).tableHeaders()
	if len(headers) != 2 || headers[0].addr != m.blocks[1].base+scanChunk-24 || headers[1].addr != m.blocks[1].base+scanChunk+8 {
		t.Fatalf("missing or duplicate boundary headers: %+v", headers)
	}
}
