// SPDX-License-Identifier: MIT

package jploc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// InstallTWText uses only the immutable, SHA-256-addressed packages on the
// existing asset mirror. No lookup of a JP/CN manifest or executable runtime.
func InstallTWText(ctx context.Context, dataDir, dir string, limit func(context.Context, int) error, progress func(string, int, int)) (TWTextResult, error) {
	lock, err := reviewedTW()
	if err != nil {
		return TWTextResult{}, err
	}
	s, err := newTWSession(lock, dataDir, dir)
	if err != nil {
		return TWTextResult{}, err
	}
	s.m.RemoteClient.BaseURL = DefaultCNBaseURL
	s.m.RemoteClient.RateLimit = limit
	return s.installOnline(ctx, progress)
}

func (s *twSession) installOnline(ctx context.Context, progress func(string, int, int)) (TWTextResult, error) {
	if progress == nil {
		progress = func(string, int, int) {}
	}
	progress("正在核对台服版本与原件", 0, 1)
	status, err := s.run(ctx, "check", "")
	if err != nil || status.Installed() {
		return status, err
	}
	if err = checkStoppedFor(s.dir, s.m.Profile().Executable); err != nil {
		return status, err
	}
	if err = ctx.Err(); err != nil {
		return status, err
	}
	lock := s.lock
	if len(lock.Parts) != int((lock.Size+adaptiveChunk-1)/adaptiveChunk) {
		return status, errors.New("台服差异包分片清单不完整")
	}
	for _, sum := range lock.Parts {
		if !digest.MatchString(sum) {
			return status, errors.New("台服差异包分片摘要无效")
		}
	}
	folder := s.m.path("packages", lock.SHA256)
	if err = checkTWDataRoot(s.dir, folder, ""); err != nil {
		return status, err
	}
	if err = os.MkdirAll(folder, 0755); err != nil {
		return status, err
	}
	item := adaptiveInput{name: lock.Review.ID + ".twp", hash: lock.SHA256, size: lock.Size}
	if err = s.m.downloadPackage(ctx, folder, item, lock.Parts, progress); err != nil {
		if ctx.Err() != nil {
			return status, ctx.Err()
		}
		return status, fmt.Errorf("台服简体化下载未完成，已校验的分片可复用。%w", err)
	}
	if err = ctx.Err(); err != nil {
		return status, err
	}
	// Recheck both the game and the pack under the normal transaction lock.
	progress("正在备份并安装台服简体化", 0, 1)
	status, err = s.run(ctx, "apply", filepath.Join(folder, item.name))
	if err == nil {
		progress("台服简体化已安装", 1, 1)
	}
	return status, err
}
