package jploc

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestInstalledAdaptiveCatalog(t *testing.T) {
	local := LocalInfo{ResVer: "123", GameVersion: "2.3.0", ClientVersion: "2.0.0", DiffNo: "4"}
	for _, eol := range []string{"\n", "\r\n"} {
		before := []string{"$CLIENT_VER:2.0.0", "$GAME_VER:2.3.0", "$RES_VER:123", "$CLIENT_VER_COMP_MODE:TARGET"}
		after := []string{"$BIN_DIFF_PATCH_FILE:p_4_u.x.arcx|aa|1|@bb|U", "x.arcx|bb|5|@SCR|"}
		start := strings.Join(before, eol) + eol
		end := strings.Join(after, eol)
		index := "$BIN_DIFF_PATCH_VER:4" + eol + "$BIN_DIFF_PATCH_INFO:3|122|1|100" + eol + "$BIN_DIFF_PATCH_INFO:4|123|1|80" + eol
		raw := []byte(start + index + end)
		clean := []byte(start + end)
		b, e := normalizedCatalog(raw, local)
		if e != nil || !bytes.Equal(b, clean) {
			t.Fatalf("wrong normalization: %q, %v", b, e)
		}
		hash := fmt.Sprintf("%x", md5.Sum(clean))
		got, e := matchAdaptiveCatalog(raw, hash, local)
		if e != nil || got != fmt.Sprintf("%x", sha256.Sum256(raw)) {
			t.Fatalf("catalog rejected: %s, %v", got, e)
		}
		for _, bad := range []string{start + end, start + index + index + end,
			start + strings.Replace(index, "4|123", "4|124", 1) + end,
			start + strings.Replace(index, "VER:4", "VER:3", 1) + end,
			start + index + "y" + end,
			start + strings.Replace(index, "3|122", "4|123", 1) + end} {
			if _, err := matchAdaptiveCatalog([]byte(bad), hash, local); err == nil {
				t.Errorf("accepted inconsistent catalog %q", bad)
			}
		}
		local2 := local
		local2.GameVersion = "2.2.0"
		if _, err := matchAdaptiveCatalog(raw, hash, local2); err == nil {
			t.Error("accepted another game version")
		}
	}
}
