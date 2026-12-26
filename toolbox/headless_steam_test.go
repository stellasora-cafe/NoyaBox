// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"hash/crc64"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stellasora-cafe/noyabox/jploc"
)

type fakeHeadlessPatchManager struct {
	decision      *jploc.ProtectedLaunchDecision
	protectErr    error
	protectCalled bool
	lastReq       jploc.ProtectedLaunchRequest

	status     jploc.InstallStatus
	inspectErr error
}

func (f *fakeHeadlessPatchManager) PrepareProtectedLaunch(_ context.Context, req jploc.ProtectedLaunchRequest) (*jploc.ProtectedLaunchDecision, error) {
	f.protectCalled = true
	f.lastReq = req
	if f.protectErr != nil {
		return nil, f.protectErr
	}
	if f.decision != nil {
		return f.decision, nil
	}
	return &jploc.ProtectedLaunchDecision{AllowLaunch: true}, nil
}

func (f *fakeHeadlessPatchManager) PrepareForRepair(context.Context, string) (*jploc.RepairPrepResult, error) {
	return &jploc.RepairPrepResult{}, nil
}

func (f *fakeHeadlessPatchManager) Inspect(string) (jploc.InstallStatus, error) {
	return f.status, f.inspectErr
}

func writeTestGameInstall(t *testing.T, profile regionProfile, version string, files map[string][]byte) (string, manifest) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), profile.tag)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	var entries []gameFile
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0644); err != nil {
			t.Fatal(err)
		}
		hash := strconv.FormatUint(crc64.Checksum(content, checksumTable), 10)
		size := int64(len(content))
		path := "/" + rel
		entries = append(entries, gameFile{
			Path: path,
			Hash: hash,
			Size: size,
			VC:   validationCode(path, hash, strconv.FormatInt(size, 10)),
		})
	}
	basis := "2026-test"
	m := manifest{
		Name:    profile.tag,
		Version: version,
		Basis:   basis,
		VC:      validationCode(profile.tag, version, basis),
		Files:   entries,
	}
	mRaw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestName), mRaw, 0644); err != nil {
		t.Fatal(err)
	}
	cfg := gameConfig{
		Tag:     profile.tag,
		Name:    profile.gameName,
		Version: version,
		VC:      validationCode(profile.tag, profile.gameName, version),
	}
	cfgRaw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, configName), cfgRaw, 0644); err != nil {
		t.Fatal(err)
	}
	return dir, m
}

func TestHeadlessSteamLaunchHappyPath(t *testing.T) {
	dataDir := t.TempDir()
	gameDir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
		cnProfile.executable:                            []byte("cn-game-exe-bytes"),
		cnProfile.dataPrefix + "/StreamingAssets/a.bin": []byte("asset-a"),
	})
	if err := os.WriteFile(filepath.Join(dataDir, cnProfile.pathFile), []byte(gameDir), 0600); err != nil {
		t.Fatal(err)
	}

	mgr := &fakeHeadlessPatchManager{
		decision: &jploc.ProtectedLaunchDecision{
			AllowLaunch: true,
			Warning:     "原文件备份缺失或不完整",
		},
	}
	var launchedDir string
	var launchedParams []string
	deps := headlessLaunchDeps{
		resolveDir:  resolveInstallDirectory,
		gameRunning: func(regionProfile, string) bool { return false },
		latestGame: func(context.Context, regionProfile) (gameVersion, error) {
			return gameVersion{Version: "2.0.0", Params: []string{"-popupwindow", "-screen-fullscreen", "0"}}, nil
		},
		officialManifest: func(context.Context, regionProfile, string, string) (manifest, error) {
			t.Fatal("officialManifest should not be called in local check mode")
			return manifest{}, nil
		},
		newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
			return mgr
		},
		launchAndWait: func(_ context.Context, profile regionProfile, dir string, params []string) (bool, error) {
			if profile.id != regionCN {
				t.Fatalf("unexpected profile %q", profile.id)
			}
			launchedDir = dir
			launchedParams = slices.Clone(params)
			return true, nil
		},
	}

	ok := tryHeadlessSteamLaunch(context.Background(), dataDir, "cn", true, deps)
	if !ok {
		t.Fatal("expected headless launch to succeed")
	}
	if !mgr.protectCalled {
		t.Fatal("expected protected launch check to run")
	}
	if !mgr.lastReq.CheckCloudLatest || mgr.lastReq.AutoRestoreOnUpdate == nil || *mgr.lastReq.AutoRestoreOnUpdate {
		t.Fatalf("unexpected protected launch request: %+v", mgr.lastReq)
	}
	if launchedDir != gameDir {
		t.Fatalf("launchedDir = %q, want %q", launchedDir, gameDir)
	}
	wantParams := []string{"-popupwindow", "-screen-fullscreen", "0"}
	if !slices.Equal(launchedParams, wantParams) {
		t.Fatalf("launchedParams = %v, want %v", launchedParams, wantParams)
	}
}

func TestHeadlessSteamLaunchExcludesManagedLocalizedAssets(t *testing.T) {
	dataDir := t.TempDir()
	assetRel := jpProfile.dataPrefix + "/StreamingAssets/Localize/zh.bin"
	gameDir, _ := writeTestGameInstall(t, jpProfile, "2.0.0", map[string][]byte{
		jpProfile.executable: []byte("jp-game-exe-bytes"),
		assetRel:             []byte("orig"),
	})
	if err := os.WriteFile(filepath.Join(dataDir, jpProfile.pathFile), []byte(gameDir), 0600); err != nil {
		t.Fatal(err)
	}
	// Replace localized asset with different size so findDamaged flags it,
	// then let manager.Inspect mark it as a managed patched file.
	if err := os.WriteFile(filepath.Join(gameDir, filepath.FromSlash(assetRel)), []byte("localized-content-longer"), 0644); err != nil {
		t.Fatal(err)
	}

	mgr := &fakeHeadlessPatchManager{
		decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true},
		status: jploc.InstallStatus{
			Files: map[string]string{
				assetRel: "patched",
			},
		},
	}
	launched := false
	deps := headlessLaunchDeps{
		resolveDir:  resolveInstallDirectory,
		gameRunning: func(regionProfile, string) bool { return false },
		latestGame: func(context.Context, regionProfile) (gameVersion, error) {
			return gameVersion{Version: "2.0.0"}, nil
		},
		newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
			return mgr
		},
		launchAndWait: func(_ context.Context, profile regionProfile, _ string, _ []string) (bool, error) {
			if profile.id != regionJP {
				t.Fatalf("expected jp profile, got %q", profile.id)
			}
			launched = true
			return true, nil
		},
	}

	if !tryHeadlessSteamLaunch(context.Background(), dataDir, "jp", true, deps) {
		t.Fatal("expected headless JP launch with managed localized file to succeed")
	}
	if !launched {
		t.Fatal("expected launchAndWait to be invoked")
	}
}

func TestHeadlessSteamLaunchOfflineLatestGameAllowed(t *testing.T) {
	dataDir := t.TempDir()
	gameDir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
		cnProfile.executable: []byte("cn-game-exe"),
	})
	if err := os.WriteFile(filepath.Join(dataDir, cnProfile.pathFile), []byte(gameDir), 0600); err != nil {
		t.Fatal(err)
	}

	var launchedParams []string
	launched := false
	deps := headlessLaunchDeps{
		resolveDir:  resolveInstallDirectory,
		gameRunning: func(regionProfile, string) bool { return false },
		latestGame: func(context.Context, regionProfile) (gameVersion, error) {
			return gameVersion{}, errors.New("offline")
		},
		newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
			return &fakeHeadlessPatchManager{decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true}}
		},
		launchAndWait: func(_ context.Context, _ regionProfile, _ string, params []string) (bool, error) {
			launched = true
			launchedParams = params
			return true, nil
		},
	}

	if !tryHeadlessSteamLaunch(context.Background(), dataDir, "cn", true, deps) {
		t.Fatal("expected offline headless launch to succeed when patch guard allows")
	}
	if !launched || len(launchedParams) != 0 {
		t.Fatalf("launched=%v params=%v", launched, launchedParams)
	}
}

func TestHeadlessSteamLaunchRemoteAndExecutableCheckModes(t *testing.T) {
	t.Run("remote check succeeds", func(t *testing.T) {
		dataDir := t.TempDir()
		gameDir, m := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
			cnProfile.executable: []byte("cn-exe"),
		})
		if err := os.WriteFile(filepath.Join(dataDir, cnProfile.pathFile), []byte(gameDir), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "stella-launch-check"), []byte(remoteCheck), 0600); err != nil {
			t.Fatal(err)
		}
		officialCalled := false
		launched := false
		deps := headlessLaunchDeps{
			resolveDir:  resolveInstallDirectory,
			gameRunning: func(regionProfile, string) bool { return false },
			latestGame: func(context.Context, regionProfile) (gameVersion, error) {
				return gameVersion{Version: "2.0.0"}, nil
			},
			officialManifest: func(_ context.Context, _ regionProfile, version, basis string) (manifest, error) {
				officialCalled = true
				if version != "2.0.0" || basis != m.Basis {
					t.Fatalf("unexpected officialManifest args: %q %q", version, basis)
				}
				return m, nil
			},
			newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
				return &fakeHeadlessPatchManager{decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true}}
			},
			launchAndWait: func(context.Context, regionProfile, string, []string) (bool, error) {
				launched = true
				return true, nil
			},
		}
		if !tryHeadlessSteamLaunch(context.Background(), dataDir, "cn", true, deps) {
			t.Fatal("expected remote check headless launch to succeed")
		}
		if !officialCalled || !launched {
			t.Fatalf("officialCalled=%v launched=%v", officialCalled, launched)
		}
	})

	t.Run("executable check skips non-exe asset size", func(t *testing.T) {
		dataDir := t.TempDir()
		assetRel := cnProfile.dataPrefix + "/StreamingAssets/mod.bin"
		gameDir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
			cnProfile.executable: []byte("cn-exe"),
			assetRel:             []byte("orig"),
		})
		if err := os.WriteFile(filepath.Join(dataDir, cnProfile.pathFile), []byte(gameDir), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "stella-launch-check"), []byte(executableCheck), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gameDir, filepath.FromSlash(assetRel)), []byte("modded-larger"), 0644); err != nil {
			t.Fatal(err)
		}
		launched := false
		deps := headlessLaunchDeps{
			resolveDir:  resolveInstallDirectory,
			gameRunning: func(regionProfile, string) bool { return false },
			latestGame: func(context.Context, regionProfile) (gameVersion, error) {
				return gameVersion{Version: "2.0.0"}, nil
			},
			newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
				return &fakeHeadlessPatchManager{decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true}}
			},
			launchAndWait: func(context.Context, regionProfile, string, []string) (bool, error) {
				launched = true
				return true, nil
			},
		}
		if !tryHeadlessSteamLaunch(context.Background(), dataDir, "cn", true, deps) || !launched {
			t.Fatal("expected executable-only check mode to allow launch")
		}
	})
}

func TestHeadlessSteamLaunchAdditionalRegions(t *testing.T) {
	for _, r := range []launcherRegion{regionBili, regionTW, regionEN, regionKR} {
		t.Run(string(r), func(t *testing.T) {
			profile := r.profile()
			dataDir := t.TempDir()
			var dir string
			var local manifest
			if r == regionBili {
				dir = writeTestBiliInstall(t)
				local = manifest{Name: profile.tag, Version: "2.0.0.0", Files: []gameFile{
					{Path: profile.executable, Hash: "d41d8cd98f00b204e9800998ecf8427e"},
				}}
			} else {
				dir, local = writeTestGameInstall(t, profile, "2.0.0", map[string][]byte{
					profile.executable: []byte("valid"),
					"UnityPlayer.dll":  []byte("library"),
				})
			}
			steamFixtureFile(t, filepath.Join(dataDir, "stella-launch-check"), []byte(remoteCheck))
			mgr := &fakeHeadlessPatchManager{}
			launched := 0
			deps := headlessLaunchDeps{
				resolveDir: func(_ string, p regionProfile) string {
					if p.id != r {
						t.Fatalf("wrong region %s", p.id)
					}
					return dir
				},
				gameRunning: func(regionProfile, string) bool { return false },
				latestGame: func(_ context.Context, p regionProfile) (gameVersion, error) {
					if p.api == "" || p.id != r {
						t.Fatalf("unexpected version request for %s", p.id)
					}
					return gameVersion{Version: local.Version}, nil
				},
				officialManifest: func(_ context.Context, p regionProfile, _, _ string) (manifest, error) {
					if p.api == "" || p.id != r {
						t.Fatalf("unexpected manifest request for %s", p.id)
					}
					return local, nil
				},
				newManager: func(_ string, region launcherRegion, _ locSettings, _ *jploc.BestCFSelector) headlessPatchManager {
					if r != regionBili || region != r {
						t.Fatalf("unexpected patch manager for %s", region)
					}
					return mgr
				},
				launchAndWait: func(_ context.Context, p regionProfile, directory string, _ []string) (bool, error) {
					if p.id != r || directory != dir {
						t.Fatalf("wrong game %s at %q", p.id, directory)
					}
					launched++
					return true, nil
				},
			}
			launch := func() bool { return tryHeadlessSteamLaunch(t.Context(), dataDir, string(r), true, deps) }
			if !launch() || launched != 1 {
				t.Fatal("valid game did not launch")
			}
			if r == regionBili && (!mgr.protectCalled || mgr.lastReq.GameDir != dir) {
				t.Fatal("Bilibili did not check its own patch state")
			}
			path := filepath.Join(dir, profile.executable)
			if r == regionBili {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				steamFixtureFile(t, path, []byte("wrong"))
			}
			if launch() || launched != 1 {
				t.Fatal("launched with a missing or damaged executable")
			}
			if r != regionBili {
				steamFixtureFile(t, path, []byte("valid"))
				if err := os.Remove(filepath.Join(dir, "UnityPlayer.dll")); err != nil {
					t.Fatal(err)
				}
				if launch() || launched != 1 {
					t.Fatal("launched with a missing library")
				}
			}
		})
	}
}

func TestHeadlessSteamLaunchFallbackCases(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dataDir string) (context.Context, string, headlessLaunchDeps)
	}{
		{
			name: "unknown region cannot fall back to CN",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				return context.Background(), "wrong", headlessLaunchDeps{
					resolveDir: func(string, regionProfile) string {
						t.Fatal("attempted to resolve an unknown region")
						return ""
					},
				}
			},
		},
		{
			name: "missing install directory",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return "" },
					gameRunning: func(regionProfile, string) bool { return false },
				}
			},
		},
		{
			name: "wrong region folder tag",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				jpDir, _ := writeTestGameInstall(t, jpProfile, "2.0.0", map[string][]byte{
					jpProfile.executable: []byte("jp-exe"),
				})
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return jpDir },
					gameRunning: func(regionProfile, string) bool { return false },
				}
			},
		},
		{
			name: "game already running",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				dir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
					cnProfile.executable: []byte("cn-exe"),
				})
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return true },
				}
			},
		},
		{
			name: "pending maintenance marker",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				dir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
					cnProfile.executable: []byte("cn-exe"),
				})
				if err := os.WriteFile(filepath.Join(dir, pendingName), []byte(updateGame), 0600); err != nil {
					t.Fatal(err)
				}
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
				}
			},
		},
		{
			name: "missing local manifest",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				dir := filepath.Join(t.TempDir(), cnProfile.tag)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
				}
			},
		},
		{
			name: "newer remote game version",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				dir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
					cnProfile.executable: []byte("cn-exe"),
				})
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
					latestGame: func(context.Context, regionProfile) (gameVersion, error) {
						return gameVersion{Version: "2.1.0"}, nil
					},
				}
			},
		},
		{
			name: "hotfix update requires user decision",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				dir, _ := writeTestGameInstall(t, jpProfile, "2.0.0", map[string][]byte{
					jpProfile.executable: []byte("jp-exe"),
				})
				return context.Background(), "jp", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
					latestGame: func(context.Context, regionProfile) (gameVersion, error) {
						return gameVersion{Version: "2.0.0"}, nil
					},
					newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
						return &fakeHeadlessPatchManager{
							decision: &jploc.ProtectedLaunchDecision{
								AllowLaunch:       false,
								HasCompleteBackup: true,
								Probe: jploc.ProbeResult{
									Status: jploc.ProbeUpdate,
									Remote: jploc.RemoteInfo{ResVer: "20261202"},
								},
							},
						}
					},
				}
			},
		},
		{
			name: "probe unknown pauses launch",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				dir, _ := writeTestGameInstall(t, jpProfile, "2.0.0", map[string][]byte{
					jpProfile.executable: []byte("jp-exe"),
				})
				return context.Background(), "jp", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
					latestGame: func(context.Context, regionProfile) (gameVersion, error) {
						return gameVersion{Version: "2.0.0"}, nil
					},
					newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
						return &fakeHeadlessPatchManager{
							decision: &jploc.ProtectedLaunchDecision{
								AllowLaunch: false,
								Probe:       jploc.ProbeResult{Status: jploc.ProbeUnknown},
								Message:     "timeout",
							},
						}
					},
				}
			},
		},
		{
			name: "unmanaged modified streaming asset",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				assetRel := cnProfile.dataPrefix + "/StreamingAssets/mod.bin"
				dir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
					cnProfile.executable: []byte("cn-exe"),
					assetRel:             []byte("orig"),
				})
				if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(assetRel)), []byte("unmanaged-mod-longer"), 0644); err != nil {
					t.Fatal(err)
				}
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
					latestGame: func(context.Context, regionProfile) (gameVersion, error) {
						return gameVersion{Version: "2.0.0"}, nil
					},
					newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
						return &fakeHeadlessPatchManager{decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true}}
					},
				}
			},
		},
		{
			name: "corrupted executable hash",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				dir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
					cnProfile.executable: []byte("cn-exe-1234"),
				})
				// Same size, different bytes so CRC64 check catches it.
				if err := os.WriteFile(filepath.Join(dir, cnProfile.executable), []byte("cn-exe-9999"), 0644); err != nil {
					t.Fatal(err)
				}
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
					latestGame: func(context.Context, regionProfile) (gameVersion, error) {
						return gameVersion{Version: "2.0.0"}, nil
					},
					newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
						return &fakeHeadlessPatchManager{decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true}}
					},
				}
			},
		},
		{
			name: "remote manifest fetch failure",
			setup: func(t *testing.T, dataDir string) (context.Context, string, headlessLaunchDeps) {
				dir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
					cnProfile.executable: []byte("cn-exe"),
				})
				if err := os.WriteFile(filepath.Join(dataDir, "stella-launch-check"), []byte(remoteCheck), 0600); err != nil {
					t.Fatal(err)
				}
				return context.Background(), "cn", headlessLaunchDeps{
					resolveDir:  func(string, regionProfile) string { return dir },
					gameRunning: func(regionProfile, string) bool { return false },
					latestGame: func(context.Context, regionProfile) (gameVersion, error) {
						return gameVersion{Version: "2.0.0"}, nil
					},
					officialManifest: func(context.Context, regionProfile, string, string) (manifest, error) {
						return manifest{}, errors.New("cdn unreachable")
					},
					newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
						return &fakeHeadlessPatchManager{decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true}}
					},
				}
			},
		},
		{
			name: "canceled context",
			setup: func(t *testing.T, _ string) (context.Context, string, headlessLaunchDeps) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, "cn", headlessLaunchDeps{
					resolveDir: func(string, regionProfile) string {
						t.Fatal("should exit before resolveDir when ctx is canceled")
						return ""
					},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			ctx, region, deps := tc.setup(t, dataDir)
			deps.launchAndWait = func(context.Context, regionProfile, string, []string) (bool, error) {
				t.Fatalf("launchAndWait must not be called for fallback case %q", tc.name)
				return false, nil
			}
			if tryHeadlessSteamLaunch(ctx, dataDir, region, true, deps) {
				t.Fatalf("expected fallback (false) for %q", tc.name)
			}
		})
	}
}

func TestHeadlessSteamLaunchSpawnErrorFallsBack(t *testing.T) {
	dataDir := t.TempDir()
	gameDir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{
		cnProfile.executable: []byte("cn-exe"),
	})
	if err := os.WriteFile(filepath.Join(dataDir, cnProfile.pathFile), []byte(gameDir), 0600); err != nil {
		t.Fatal(err)
	}
	deps := headlessLaunchDeps{
		resolveDir:  resolveInstallDirectory,
		gameRunning: func(regionProfile, string) bool { return false },
		latestGame: func(context.Context, regionProfile) (gameVersion, error) {
			return gameVersion{Version: "2.0.0"}, nil
		},
		newManager: func(string, launcherRegion, locSettings, *jploc.BestCFSelector) headlessPatchManager {
			return &fakeHeadlessPatchManager{decision: &jploc.ProtectedLaunchDecision{AllowLaunch: true}}
		},
		launchAndWait: func(context.Context, regionProfile, string, []string) (bool, error) {
			return false, errors.New("CreateProcess failed")
		},
	}
	if tryHeadlessSteamLaunch(context.Background(), dataDir, "cn", true, deps) {
		t.Fatal("expected spawn error to fall back to GUI")
	}
}
