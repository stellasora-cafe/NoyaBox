// SPDX-License-Identifier: MIT

package jploc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// InstallTWText accepts the pinned package next to the executable or the
// identical SHA-256-addressed package on the asset mirror.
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
	if err == nil && status.External {
		return status, errors.New(status.BackupWarning)
	}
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
	if status.NeedsGameUpdate() {
		return status, errors.New("请先用台服原版完成游戏内资源更新，再安装新版简体化")
	}
	if exe, err := os.Executable(); err == nil {
		path := filepath.Join(filepath.Dir(exe), lock.Review.ID+".twp")
		if verifyPath(path, lock.SHA256) == nil {
			progress("正在从本地差异包备份并安装台服简体化", 0, 1)
			return s.run(ctx, "apply", path)
		}
	}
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
