package toolbox

import (
	"bytes"
	"context"
	"hash/crc64"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func BenchmarkDiagnosticReadback(b *testing.B) {
	dir := b.TempDir()
	data := bytes.Repeat([]byte("x"), 256<<10)
	if err := os.WriteFile(filepath.Join(dir, "file.bin"), data, 0600); err != nil {
		b.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	f := gameFile{Path: "file.bin", Size: int64(len(data)), Hash: strconv.FormatUint(crc64.Checksum(data, checksumTable), 10)}
	var v fileVerifier
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if ok, err := v.check(ctx, root, f, true); !ok || err != nil {
			b.Fatal(err)
		}
	}
}
