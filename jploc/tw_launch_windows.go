// SPDX-License-Identifier: MIT

package jploc

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/pierrec/lz4/v4"
)

const twUpstream = "https://nova-static.stargazer-games.com"
const twProbeTimeout = 12 * time.Second

// The r4 boot bundle leaves resources.assets/ClientConfig (UnityFS block
// 589) unchanged. Read only this reviewed block, without redistributing the
// client's metadata settings or trusting a configurable network destination.
// Recheck the block and its position when reviewing a new boot bundle.
func twLaunchProbe(dir string) (ProbeClient, error) {
	path, err := unlinkedPath(dir, twBootText)
	if err != nil {
		return ProbeClient{}, err
	}
	f, err := readLock(path)
	if err != nil {
		return ProbeClient{}, err
	}
	defer f.Close()
	const blockHash = "1182c86df8f276718bd2b04642ded47306afdb7a468eb2ccd46359415fcbe0d2"
	const blockOffset, blockSize, configOffset = 58744841, 33402, 61685
	block := make([]byte, blockSize)
	invalid := errors.New("无法核对台服客户端的资源配置")
	if _, err = f.ReadAt(block, blockOffset); err != nil || fmt.Sprintf("%x", sha256.Sum256(block)) != blockHash {
		return ProbeClient{}, invalid
	}
	raw := make([]byte, twBlockLimit)
	if n, err := lz4.UncompressBlock(block, raw); err != nil || n != len(raw) {
		return ProbeClient{}, invalid
	}
	cfg := raw[configOffset:]
	if string(cfg[32:44]) != "ClientConfig" || string(cfg[260:262]) != "TW" ||
		string(cfg[268:307]) != twUpstream || string(cfg[312:320]) != "Official" {
		return ProbeClient{}, invalid
	}
	return ProbeClient{ExpectedTag: twGameTag, UpstreamURL: twUpstream, MetaAESKey: string(cfg[336:352])}, nil
}

// PrepareTWLaunch is read-only. Stock installations never need a resource
// probe, including the launch immediately following a confirmed restoration.
func PrepareTWLaunch(ctx context.Context, dataDir, dir string) (*ProtectedLaunchDecision, error) {
	active, err := GuardTWText(ctx, dataDir, dir, false)
	if err != nil {
		return nil, err
	}
	if !active.Installed() {
		return &ProtectedLaunchDecision{AllowLaunch: true}, ctx.Err()
	}
	probe, err := twLaunchProbe(dir)
	if err != nil {
		return nil, err
	}
	return prepareTWLaunch(ctx, dir, active, probe, func() (TWTextResult, error) {
		return GuardTWText(ctx, dataDir, dir, false)
	})
}

func prepareTWLaunch(ctx context.Context, dir string, active TWTextResult, probe ProbeClient, recheck func() (TWTextResult, error)) (*ProtectedLaunchDecision, error) {
	// No engine lock or game file handles across network I/O. Check the
	// transaction, live targets and backups again before handing off.
	query, cancel := context.WithTimeout(ctx, twProbeTimeout)
	result := probe.ProbePatch(query, dir)
	cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	current, err := recheck()
	if err != nil {
		return nil, err
	}
	if !current.Installed() || current.External != active.External || current.releaseID != active.releaseID ||
		(!current.External && current.transactionID == "") || current.transactionID != active.transactionID {
		return nil, errors.New("检测期间台服简体化状态已变化，请重新启动检查")
	}
	d := &ProtectedLaunchDecision{
		ExternalPatch: current.External,
		Probe:         result, Message: result.Detail, PatchedCount: current.Patched,
		HasCompleteBackup: current.missingBackups == 0, MissingBackupCount: current.missingBackups,
		RestoreTransactionID: current.transactionID,
	}
	if result.Status == ProbeMatch {
		d.AllowLaunch, d.Warning = true, current.BackupWarning
	}
	return d, ctx.Err()
}

// RestoreTWForUpdate binds the confirmation to the inspected installation.
// A changed installation or pending transaction needs a new manual check.
func RestoreTWForUpdate(ctx context.Context, dataDir, dir, transactionID string) (TWTextResult, error) {
	if transactionID == "" {
		return TWTextResult{}, errors.New("请重新检查台服热更并确认还原")
	}
	lock, err := reviewedTW()
	if err != nil {
		return TWTextResult{}, err
	}
	s, err := newTWSession(lock, dataDir, dir)
	if err != nil {
		return TWTextResult{}, err
	}
	s.restoreFor = transactionID
	return s.run(ctx, "restore", "")
}
