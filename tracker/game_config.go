package tracker

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"strconv"
	"strings"
)

var gameRichTag = regexp.MustCompile("<[^>]+>")
var gameRichParam = regexp.MustCompile(`&Param[\p{Nd}]+&`)

func cleanGameText(s string) string {
	return strings.TrimSpace(gameRichParam.ReplaceAllString(gameRichTag.ReplaceAllString(s, ""), "…"))
}

func (l *luaReader) registry() uint64 {
	tables := l.fieldTables([]string{"DataTable"}, func(_ string, addr uint64) bool {
		var text, item bool
		for _, entry := range l.entries(addr) {
			switch entry.key {
			case "UIText":
				text = true
			case "Item":
				item = true
			}
		}
		return text && item
	})
	return tables["DataTable"]
}

func (l *luaReader) configTexts(registry uint64, table string) map[string]string {
	addr := l.sub(l.sub(l.sub(registry, table), "meta"), "lang")
	out := map[string]string{}
	for _, e := range l.entries(addr) {
		key, ok := e.key.(string)
		if !ok || !e.value.isString() {
			continue
		}
		if value, err := l.str(e.value.bits); err == nil {
			out[key] = value
		}
	}
	return out
}

type gameAttrConfig struct {
	index, typeID int
	value         float64
}
type rosterConfig struct {
	texts map[string]string
	attrs map[int]gameAttrConfig
}

// Only varint and length-delimited fields carry data used by the reader.
// Fixed-width fields can occur anywhere in the same protobuf message.
func parseAttrProto(data []byte) (gameAttrConfig, error) {
	var row gameAttrConfig
	for len(data) > 0 {
		key, n := binary.Uvarint(data)
		if n <= 0 {
			return gameAttrConfig{}, errors.New("invalid protobuf varint")
		}
		data = data[n:]
		field, wire := key>>3, key&7
		if field == 0 {
			return gameAttrConfig{}, errors.New("invalid protobuf field number 0")
		}
		switch wire {
		case 0:
			num, n := binary.Uvarint(data)
			if n <= 0 {
				return gameAttrConfig{}, errors.New("invalid protobuf varint")
			}
			data = data[n:]
			switch field {
			case 2:
				row.typeID = int(num)
			case 4:
				row.index = int(num)
			case 6:
				row.value = 0
			}
		case 2:
			size, n := binary.Uvarint(data)
			if n <= 0 {
				return gameAttrConfig{}, errors.New("invalid protobuf varint")
			}
			data = data[n:]
			if size > uint64(len(data)) {
				return gameAttrConfig{}, io.ErrUnexpectedEOF
			}
			switch field {
			case 2:
				row.typeID = 0
			case 4:
				row.index = 0
			case 6:
				value, err := strconv.ParseFloat(strings.TrimSpace(string(data[:size])), 64)
				if err != nil {
					value = 0
				}
				row.value = value
			}
			data = data[size:]
		case 1, 5:
			size := 4
			if wire == 1 {
				size = 8
			}
			if len(data) < size {
				return gameAttrConfig{}, io.ErrUnexpectedEOF
			}
			data = data[size:]
		default:
			return gameAttrConfig{}, fmt.Errorf("unsupported protobuf wire type %d", wire)
		}
	}
	return row, nil
}

func (l *luaReader) rosterConfig(registry uint64) rosterConfig {
	cfg := rosterConfig{map[string]string{}, map[int]gameAttrConfig{}}
	for _, table := range []string{"UIText", "Talent", "Item"} {
		maps.Copy(cfg.texts, l.configTexts(registry, table))
	}
	raw := l.sub(l.sub(registry, "CharGemAttrValue"), "raw")
	for _, e := range l.entries(raw) {
		id, ok := luaKeyInt(e.key)
		if !ok || !e.value.isString() {
			continue
		}
		size, err := l.stringSize(e.value.bits, 4<<20)
		if err != nil {
			continue
		}
		b, err := l.bytes(e.value.bits+24, int(size))
		if err != nil {
			continue
		}
		if row, err := parseAttrProto(b); err == nil {
			cfg.attrs[id] = row
		}
	}
	return cfg
}

func (c rosterConfig) text(key string, args ...any) string {
	return cleanGameText(c.texts[fmt.Sprintf(key, args...)])
}

func (c rosterConfig) attrName(id, slot int) string {
	key := ""
	switch {
	case id >= 8600 && id < 8800:
		key = "UIText.Enums_Effect_87.1"
		if slot == 1 {
			key = "UIText.Enums_Effect_86.1"
		}
	case id >= 6300 && id < 6400:
		key = "UIText.Attr_Hp.1"
	}
	if name := c.texts[key]; key != "" && name != "" {
		return cleanGameText(name)
	}
	if index := c.attrs[id].index; index != 0 {
		if name := c.texts[fmt.Sprintf("UIText.Enums_Effect_%d.1", index)]; name != "" {
			return cleanGameText(name)
		}
	}
	return c.text("UIText.Enums_Effect_%d.1", id/100)
}
