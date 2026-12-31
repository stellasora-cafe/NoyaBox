// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/stellasora-cafe/noyabox/jploc"
)

const headlessVersionTimeout = 8 * time.Second

type headlessPatchManager interface {
	locGuard
	Inspect(gameDir string) (jploc.InstallStatus, error)
}

type headlessLaunchDeps struct {
	resolveDir       func(dataDir string, profile regionProfile) string
	gameRunning      func(profile regionProfile, dir string) bool
	latestGame       func(ctx context.Context, profile regionProfile) (gameVersion, error)
	officialManifest func(ctx context.Context, profile regionProfile, version, basis string) (manifest, error)
	newManager       func(dataDir string, region launcherRegion, settings locSettings) headlessPatchManager
	launchAndWait    func(ctx context.Context, profile regionProfile, dir string, params []string) (bool, error)
}

func defaultHeadlessLaunchDeps() headlessLaunchDeps {
	return headlessLaunchDeps{
		resolveDir: savedInstallDirectory,
		gameRunning: func(profile regionProfile, dir string) bool {
			return profile.gameRunning(dir)
		},
		latestGame: func(ctx context.Context, profile regionProfile) (gameVersion, error) {
			return profile.latestGame(ctx)
		},
		officialManifest: func(ctx context.Context, profile regionProfile, version, basis string) (manifest, error) {
			m, _, err := profile.officialManifest(ctx, version, basis)
			return m, err
		},
		newManager: func(dataDir string, region launcherRegion, settings locSettings) headlessPatchManager {
			return newPatchManager(dataDir, region, settings)
		},
		launchAndWait: func(ctx context.Context, profile regionProfile, dir string, params []string) (bool, error) {
			return profile.launchGameAndWait(ctx, dir, params)
		},
	}
}

// TryHeadlessSteamLaunch runs the full pre-launch verification headlessly
// without creating a GUI window, GPU swap chain, or single-instance lock.
//
// When all checks pass, it spawns the game directly inside Steam's process tree
// and waits until the game exits, returning true. When user action is needed
// (missing install, pending maintenance, game update, game already running,
// hotfix restore decision, modified unlocalized assets, or launch failure), it
// returns false so the caller can fall back cleanly to the normal GUI window.
func TryHeadlessSteamLaunch(ctx context.Context, dataDir, region string, protected bool, beforeLaunch ...func()) bool {
	deps := defaultHeadlessLaunchDeps()
	launch := deps.launchAndWait
	deps.launchAndWait = func(ctx context.Context, profile regionProfile, dir string, params []string) (bool, error) {
		for _, fn := range beforeLaunch {
			fn()
		}
		return launch(ctx, profile, dir, params)
	}
	return tryHeadlessSteamLaunch(ctx, dataDir, region, protected, deps)
}

func tryHeadlessSteamLaunch(ctx context.Context, dataDir, region string, protected bool, deps headlessLaunchDeps) bool {
	if ctx.Err() != nil || (region != "" && !ValidRegion(region)) {
		return false
	}
	profile := initialRegion(dataDir, region).profile()
	directory := deps.resolveDir(dataDir, profile)
	if !filepath.IsAbs(directory) || steamGlobalPath(directory) || profile.otherInstallTag(filepath.Base(filepath.Clean(directory))) {
		return false
	}
	if deps.gameRunning(profile, directory) {
		return false
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		return false
	}
	closedRoot := false
	closeRoot := func() {
		if !closedRoot {
			closedRoot = true
			_ = root.Close()
		}
	}
	defer closeRoot()

	if _, err := root.Stat(pendingName); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	m, err := profile.localManifest(root)
	if err != nil || m.Version == "" {
		return false
	}

	var params []string
	if profile.api != "" {
		versionCtx, cancelVersion := context.WithTimeout(ctx, headlessVersionTimeout)
		remote, versionErr := deps.latestGame(versionCtx, profile)
		cancelVersion()
		if ctx.Err() != nil {
			return false
		}
		if versionErr == nil {
			if newerVersion(remote.Version, m.Version) {
				return false
			}
			params = remote.Params
		}
	}

	var inspect func(string) (jploc.InstallStatus, error)
	if profile.id.supportsPatch() {
		settings := loadPatchSettings(dataDir, profile.id)
		manager := deps.newManager(dataDir, profile.id, settings)
		if _, err := protectLocLaunch(ctx, manager, profile.id, protected || settings.JPLocProtectedLaunch, directory); err != nil {
			return false
		}
		inspect = manager.Inspect
	} else if profile.id == regionTW {
		inspect = twLaunchInspector(ctx, dataDir)
	}

	checkMode := readLaunchCheck(dataDir)
	if checkMode == remoteCheck && profile.api != "" {
		official, err := deps.officialManifest(ctx, profile, m.Version, m.Basis)
		if err != nil {
			return false
		}
		m = official
	}
	if err := profile.verifyLaunchManifest(ctx, root, m, checkMode, directory, false, inspect, nil); err != nil {
		return false
	}
	if profile.id == regionTW {
		d, err := prepareTWLaunch(ctx, dataDir, directory)
		if err != nil || (!d.Restored && (!d.AllowLaunch || d.Warning != "")) || deps.gameRunning(profile, directory) || ctx.Err() != nil {
			return false // Let the normal window display any decision or warning.
		}
	}

	// Release the directory handle before blocking for the full game session.
	closeRoot()

	launched, err := deps.launchAndWait(ctx, profile, directory, params)
	return launched && err == nil
}
