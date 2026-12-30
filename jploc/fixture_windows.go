//go:build diagnostic_fixture

// SPDX-License-Identifier: MIT
package jploc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
)

// Feed the real merger's output validator a single inconsistent row.
func CheckSyntheticMerge(ctx context.Context, dir string) error {
	profile := CNUncensorProfile()
	digest := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	f := File{Layer: "disc", Path: "Persistent_Store/AssetBundles/disc.unity3d", OriginalSHA256: digest("base"), PatchedSHA256: digest("expected output")}
	row := mergeRow{File: f}
	row.PatchedSHA256 = digest("other output")
	data, err := json.Marshal([]mergeRow{row})
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "output.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	evidence.Mark(ctx, "merge", "none")
	evidence.Note(ctx, evidence.Step{Detail: profile.ModuleFor(f.Layer), File: &evidence.File{Path: f.Path}})
	_, err = validateReport(profile, dir, path, []File{f})
	if err != nil {
		evidence.Mark(ctx, "merge", "merge_failed")
	}
	return evidence.WrapFailure(ctx, err)
}
