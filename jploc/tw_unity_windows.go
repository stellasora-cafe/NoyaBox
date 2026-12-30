// SPDX-License-Identifier: MIT

package jploc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	"github.com/pierrec/lz4/v4"
)

// TWU2 records the layout of the reviewed UnityFS blocks without the LZ4
// literal bytes. Reconstruct those from the player's own decoded blocks and a
// small field delta. This keeps embedded fonts, atlases and artwork local.
// The file, recipe and result are each checked against the compiled baseline.
const twBlockLimit = 128 << 10
const twExpandedLimit = 96 << 20

var errTWUnity = errors.New("台服字体或界面差异损坏")

type twCursor struct {
	data []byte
	err  bool
}

func (c *twCursor) take(n int) []byte {
	if c.err || n < 0 || n > len(c.data) {
		c.err = true
		return nil
	}
	v := c.data[:n]
	c.data = c.data[n:]
	return v
}
func (c *twCursor) byte() byte {
	b := c.take(1)
	if c.err {
		return 0
	}
	return b[0]
}
func (c *twCursor) size() int {
	b := c.take(4)
	if c.err {
		return 0
	}
	return int(binary.LittleEndian.Uint32(b))
}
func (c *twCursor) run(n int) int {
	if n == 15 {
		for !c.err {
			x := int(c.byte())
			n += x
			if n > twBlockLimit {
				c.err = true
				return 0
			}
			if x != 255 {
				break
			}
		}
	}
	return n
}

// Copy the token, extended lengths and offset, inserting each run of literal
// bytes from the reconstructed block. A match consumes output but no literals.
func restoreTWLZ4(out *bytes.Buffer, layout, block []byte) error {
	c := twCursor{data: layout}
	pos := 0
	for len(c.data) > 0 && !c.err {
		start := c.data
		token := int(c.byte())
		n := c.run(token >> 4)
		if c.err || n > len(block)-pos {
			return errTWUnity
		}
		out.Write(start[:len(start)-len(c.data)])
		out.Write(block[pos : pos+n])
		pos += n
		if len(c.data) == 0 {
			if pos != len(block) {
				return errTWUnity
			}
			return nil
		}
		start = c.data
		pair := c.take(2)
		if c.err {
			return errTWUnity
		}
		offset := int(binary.LittleEndian.Uint16(pair))
		match := 4 + c.run(token&15)
		if c.err || offset == 0 || offset > pos || match > len(block)-pos {
			return errTWUnity
		}
		out.Write(start[:len(start)-len(c.data)])
		pos += match
	}
	return errTWUnity
}

func expandedTWSource(src io.ReaderAt, c *twCursor, limit int64) ([]byte, error) {
	blocks := c.size()
	if blocks <= 0 || blocks > 1024 {
		return nil, errTWUnity
	}
	var headers [][3]int
	total := 0
	for range blocks {
		off, size, raw := c.size(), c.size(), c.size()
		if c.err || off < 0 || size < 1 || size > raw || raw > twBlockLimit || int64(off)+int64(size) > limit || total+raw > twExpandedLimit {
			return nil, errTWUnity
		}
		total += raw
		headers = append(headers, [3]int{off, size, raw})
	}
	buf := make([]byte, total)
	scratch := make([]byte, twBlockLimit)
	pos := 0
	for _, h := range headers {
		off, size, raw := h[0], h[1], h[2]
		if _, e := src.ReadAt(scratch[:size], int64(off)); e != nil {
			return nil, e
		}
		if size == raw {
			copy(buf[pos:pos+raw], scratch[:size])
		} else {
			n, e := lz4.UncompressBlock(scratch[:size], buf[pos:pos+raw])
			if e != nil || n != raw {
				return nil, errTWUnity
			}
		}
		pos += raw
	}
	return buf, nil
}

func twUnityReplay(src io.ReaderAt, delta []byte, rec twRecord) (io.Reader, error) {
	if len(delta) < 4 || string(delta[:4]) != "TWU2" || rec.PatchedSize <= 0 || rec.PatchedSize > 96<<20 {
		return nil, errTWUnity
	}
	c := twCursor{data: delta[4:]}
	original, err := expandedTWSource(src, &c, rec.OriginalSize)
	if err != nil {
		return nil, err
	}
	size, copied, length := c.size(), c.size(), c.size()
	program := c.take(length)
	if c.err || size < 1 || size > twExpandedLimit || copied < 0 || copied > size {
		return nil, errTWUnity
	}
	uncompressed := twRecord{OriginalSize: int64(len(original)), File: File{PatchedSize: int64(size)}, CopyBytes: int64(copied)}
	fields, err := twReplay(bytes.NewReader(original), program, uncompressed)
	if err != nil {
		return nil, err
	}
	head := c.size()
	if head < 64 || head > 64<<10 {
		return nil, errTWUnity
	}
	var out bytes.Buffer
	out.Grow(int(rec.PatchedSize))
	out.Write(c.take(head))
	if !bytes.HasPrefix(out.Bytes(), []byte("UnityFS\x00")) {
		return nil, errTWUnity
	}
	block := make([]byte, twBlockLimit)
	var reused int64
	for len(c.data) > 0 && !c.err {
		op, n := c.byte(), c.size()
		if n < 1 || n > twBlockLimit || n > size || int64(out.Len()) >= rec.PatchedSize {
			return nil, errTWUnity
		}
		if _, err = io.ReadFull(fields, block[:n]); err != nil {
			return nil, err
		}
		size -= n
		switch op {
		case 0:
			offset, count := c.size(), c.size()
			if c.err || offset < 0 || count < 1 || count > n || int64(offset)+int64(count) > rec.OriginalSize {
				return nil, errTWUnity
			}
			if _, err = io.CopyN(&out, io.NewSectionReader(src, int64(offset), int64(count)), int64(count)); err != nil {
				return nil, err
			}
			reused += int64(count)
		case 1:
			out.Write(block[:n])
		case 2:
			length := c.size()
			if length <= 0 || length > twBlockLimit {
				return nil, errTWUnity
			}
			if err = restoreTWLZ4(&out, c.take(length), block[:n]); err != nil {
				return nil, err
			}
		default:
			return nil, errTWUnity
		}
	}
	if c.err || size != 0 || int64(out.Len()) != rec.PatchedSize || reused != rec.CopyBytes {
		return nil, errTWUnity
	}
	return bytes.NewReader(out.Bytes()), nil
}
