package tracker

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	textunicode "golang.org/x/text/encoding/unicode"
)

const (
	luaNil        = 0
	luaBool       = 1
	luaFloat      = 3
	luaInt        = 0x13
	luaShort      = 0x44
	luaTable      = 0x45
	luaLong       = 0x54
	maxLuaEntries = 100_000
)

var little = binary.LittleEndian

type tValue struct {
	bits uint64
	tag  int32
}

func (v tValue) isString() bool { return v.tag == luaShort || v.tag == luaLong }
func (v tValue) table() uint64 {
	if v.tag == luaTable {
		return v.bits
	}
	return 0
}

func (v tValue) number() float64 {
	switch v.tag {
	case luaInt:
		return float64(int64(v.bits))
	case luaFloat:
		return math.Float64frombits(v.bits)
	}
	return 0
}

func (v tValue) integer() (int, bool) {
	switch v.tag {
	case luaInt:
		return int(int64(v.bits)), true
	case luaBool:
		if int32(v.bits) != 0 {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

type luaReader struct {
	ctx     context.Context
	mem     memoryReader
	session *nativeGameSession
	strict  bool
}

func (l *luaReader) bytes(addr uint64, n int) ([]byte, error) {
	if err := l.ctx.Err(); err != nil {
		return nil, err
	}
	data := make([]byte, n)
	if err := l.mem.Read(addr, data); err != nil {
		return nil, err
	}
	return data, nil
}

func unpackValue(data []byte) tValue {
	return tValue{little.Uint64(data), int32(little.Uint32(data[8:]))}
}

func (l *luaReader) value(addr uint64) (tValue, error) {
	data, err := l.bytes(addr, 16)
	if err != nil {
		return tValue{}, err
	}
	return unpackValue(data), nil
}

func (l *luaReader) stringSize(addr uint64, limit uint64) (uint64, error) {
	h, err := l.bytes(addr, 24)
	if err != nil {
		return 0, err
	}
	var n uint64
	switch h[8] {
	case 4:
		n = uint64(h[11])
	case 20:
		n = little.Uint64(h[16:])
	default:
		return 0, fmt.Errorf("0x%x is not a Lua string", addr)
	}
	if n > limit {
		return 0, errors.New("invalid Lua string length")
	}
	return n, nil
}

func (l *luaReader) str(addr uint64) (string, error) {
	size, err := l.stringSize(addr, 16<<20)
	if err != nil || size == 0 {
		return "", err
	}
	if !readable(l.mem.Regions(), addr+24, size) {
		return "", errors.New("invalid Lua string length")
	}
	b, err := l.bytes(addr+24, int(size))
	if err != nil || utf8.Valid(b) {
		return string(b), err
	}
	// Replace each malformed UTF-8 subsequence once, including a truncated suffix.
	return textunicode.UTF8.NewDecoder().String(string(b))
}

type luaHeader struct {
	addr, array, nodes   uint64
	arraySize, nodeCount int
}

func (l *luaReader) header(addr uint64) (luaHeader, error) {
	b, err := l.bytes(addr, 48)
	if err != nil {
		return luaHeader{}, err
	}
	if b[8] != 5 {
		return luaHeader{}, fmt.Errorf("0x%x is not a Lua table", addr)
	}
	n := little.Uint32(b[12:])
	if b[11] > 24 || n > maxLuaEntries {
		return luaHeader{}, errors.New("unreasonable Lua table size")
	}
	h := luaHeader{addr, little.Uint64(b[16:]), little.Uint64(b[24:]), int(n), 1 << b[11]}
	if h.nodeCount+h.arraySize > maxLuaEntries {
		return luaHeader{}, errors.New("Lua table exceeds entry limit")
	}
	return h, nil
}

type luaSlot struct{ key, value tValue }

func (l *luaReader) slots(addr uint64) ([]luaSlot, error) {
	h, err := l.header(addr)
	if err != nil {
		return nil, err
	}
	slots := []luaSlot{}
	// A readable array or hash part takes one process read. Retry slot by
	// slot on a partial page, so adjacent readable entries are retained.
	for _, part := range []struct {
		base         uint64
		count, width int
	}{{h.array, h.arraySize, 16}, {h.nodes, h.nodeCount, 32}} {
		if part.count == 0 {
			continue
		}
		data, _ := l.bytes(part.base, part.count*part.width)
		for i := 0; i < part.count; i++ {
			if err := l.ctx.Err(); err != nil {
				return nil, err
			}
			var raw []byte
			if data != nil {
				raw = data[i*part.width : (i+1)*part.width]
			} else {
				raw, err = l.bytes(part.base+uint64(i*part.width), part.width)
				if err != nil {
					if l.strict {
						return nil, err
					}
					continue
				}
			}
			v := unpackValue(raw)
			if v.tag == luaNil {
				continue
			}
			k := tValue{uint64(i + 1), luaInt}
			if part.width == 32 {
				k = unpackValue(raw[16:])
			}
			if k.tag != luaNil {
				slots = append(slots, luaSlot{k, v})
			}
		}
	}
	return slots, nil
}

type luaEntry struct {
	key   any
	value tValue
}

func (l *luaReader) entries(addr uint64) []luaEntry {
	if addr == 0 {
		return nil
	}
	slots, _ := l.slots(addr)
	result := make([]luaEntry, 0, len(slots))
	for _, slot := range slots {
		var key any
		if slot.key.tag == luaInt {
			key = int(int64(slot.key.bits))
		} else if slot.key.isString() {
			if s, err := l.str(slot.key.bits); err == nil {
				key = s
			}
		}
		result = append(result, luaEntry{key, slot.value})
	}
	return result
}

func (l *luaReader) field(addr uint64, name string) (tValue, bool) {
	if addr == 0 {
		return tValue{}, false
	}
	h, err := l.header(addr)
	if err != nil {
		return tValue{}, false
	}
	// Nil values still count as fields in discovery scoring.
	data, _ := l.bytes(h.nodes, h.nodeCount*32)
	for i := 0; i < h.nodeCount; i++ {
		if l.ctx.Err() != nil {
			break
		}
		node := h.nodes + uint64(i)*32
		var k tValue
		if data != nil {
			k = unpackValue(data[i*32+16:])
		} else {
			k, err = l.value(node + 16)
			if err != nil {
				return tValue{}, false
			}
		}
		if !k.isString() {
			continue
		}
		if key, err := l.str(k.bits); err == nil && key == name {
			if data != nil {
				return unpackValue(data[i*32:]), true
			}
			v, err := l.value(node)
			return v, err == nil
		}
	}
	return tValue{}, false
}

func (l *luaReader) sub(addr uint64, name string) uint64 {
	v, _ := l.field(addr, name)
	return v.table()
}

func (l *luaReader) entry(addr uint64, key int) tValue {
	for _, e := range l.entries(addr) {
		if e.key == key {
			return e.value
		}
	}
	return tValue{}
}

func (l *luaReader) intFields(addr uint64) map[string]int {
	out := map[string]int{}
	for _, e := range l.entries(addr) {
		if key, ok := e.key.(string); ok {
			if n, ok := e.value.integer(); ok {
				out[key] = n
			}
		}
	}
	return out
}

func (l *luaReader) intArray(addr uint64) []int {
	out := []int{}
	for _, e := range l.entries(addr) {
		if e.value.tag == luaInt {
			out = append(out, int(int64(e.value.bits)))
		}
	}
	return out
}

func (l *luaReader) stringField(addr uint64, name string) string {
	v, _ := l.field(addr, name)
	if !v.isString() {
		return ""
	}
	s, _ := l.str(v.bits)
	return s
}

// luaObject retains hash traversal order, which is observable in sparse Ids.
type luaPair struct{ key, value any }
type luaObject []luaPair

func (o luaObject) get(key any) (any, bool) {
	for _, e := range o {
		if e.key == key {
			return e.value, true
		}
	}
	return nil, false
}

func (o luaObject) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, len(o))
	for _, e := range o {
		m[fmt.Sprint(e.key)] = e.value
	}
	return json.Marshal(m)
}

func (l *luaReader) decode(v tValue, depth int, path map[uint64]bool) (any, error) {
	switch v.tag {
	case luaBool:
		return int32(v.bits) != 0, nil
	case luaInt:
		return int64(v.bits), nil
	case luaFloat:
		n := math.Float64frombits(v.bits)
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, nil
		}
		return n, nil
	case luaShort, luaLong:
		return l.str(v.bits)
	case luaTable:
		if depth >= 14 {
			return "<max-depth>", nil
		}
		if path[v.bits] {
			return "<cycle>", nil
		}
		if path == nil {
			path = map[uint64]bool{}
		}
		path[v.bits] = true
		defer delete(path, v.bits)
		slots, err := l.slots(v.bits)
		if err != nil {
			return nil, err
		}
		list := make([]any, len(slots))
		dense := true
		index := make(map[any]int, len(slots))
		obj := make(luaObject, 0, len(slots))
		for _, slot := range slots {
			key, err := l.decode(slot.key, depth+1, path)
			if err != nil {
				return nil, err
			}
			val, err := l.decode(slot.value, depth+1, path)
			if err != nil {
				return nil, err
			}
			switch key.(type) {
			case string, int64, float64, bool:
			default:
				dense = false
				continue
			}
			n, integer := key.(int64)
			if !integer || n < 1 || n > int64(len(list)) {
				dense = false
			} else {
				list[n-1] = val
			}
			// Python dict keys use numeric equality for integral floats and bools.
			comparable := key
			switch k := key.(type) {
			case bool:
				if k {
					comparable = int64(1)
				} else {
					comparable = int64(0)
				}
			case float64:
				if float64(int64(k)) == k {
					comparable = int64(k)
				}
			}
			if i, exists := index[comparable]; exists {
				dense = false
				obj[i].value = val
			} else {
				index[comparable] = len(obj)
				obj = append(obj, luaPair{key, val})
			}
		}
		if dense {
			return list, nil
		}
		return obj, nil
	}
	return nil, nil
}

func luaKeyInt(k any) (int, bool) {
	switch x := k.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	case float64:
		return int(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}
