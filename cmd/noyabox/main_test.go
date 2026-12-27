package main

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stellasora-cafe/noyabox"
)

func TestStartupDataMigration(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("uses Windows APPDATA")
	}
	base := t.TempDir()
	t.Setenv("APPDATA", base)
	current, legacy := filepath.Join(base, noyabox.ID), filepath.Join(base, noyabox.LegacyDataDirName)
	if err := os.MkdirAll(filepath.Join(legacy, "tracker"), 0700); err != nil {
		t.Fatal(err)
	}
	argsDir := func(args ...string) string {
		t.Helper()
		dir, _, _, _, _, err := parseLauncherArgs(flag.NewFlagSet("test", flag.ContinueOnError), args)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	custom := filepath.Join(t.TempDir(), "ss-cafe-tool")
	if argsDir("--from-steam", "--data-dir", custom) != custom || argsDir("--data-dir", legacy) != legacy {
		t.Fatal("custom profile was redirected")
	}
	if dir, src, err := prepareDataDir(custom); err != nil || dir != custom || src != "" {
		t.Fatal(dir, src, err)
	}
	steamDir := argsDir("--from-steam", "--data-dir", legacy)
	if noyabox.DevBuild {
		if steamDir != legacy {
			t.Fatal("devbuild redirected a Steam profile")
		}
		return
	}
	if steamDir != "" || argsDir("--from-steam", "--data-dir", current) != "" {
		t.Fatal("Steam shortcuts must follow the default profile")
	}
	if dir, src, err := prepareDataDir(steamDir); err != nil || dir != current || src != legacy || !sameDataDir(dir, "", "") {
		t.Fatal(dir, src, err)
	}
	if _, err := os.Lstat(current); !os.IsNotExist(err) {
		t.Fatal("prompt must not initialize the destination", err)
	}
	if err := os.Mkdir(current, 0700); err != nil {
		t.Fatal(err)
	}
	if dir, src, err := prepareDataDir(""); err != nil || dir != current || src != "" {
		t.Fatal("already decided", dir, src, err)
	}
}

func TestSteamCampTrayConsent(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "camp"), 0700); err != nil {
		t.Fatal(err)
	}
	put := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("noyabox-consent.txt", "1.0")
	put("camp-consent.txt", "1.0")
	if canStartCampTray(dir) {
		t.Fatal("no saved grant")
	}
	put("camp/authorization.dat", "fixture")
	if !canStartCampTray(dir) {
		t.Fatal("current agreements and a saved grant should start the resident")
	}
	for _, name := range []string{"camp-consent.txt", "noyabox-consent.txt"} {
		put(name, "outdated")
		if canStartCampTray(dir) {
			t.Fatal("accepted outdated", name)
		}
		put(name, "1.0")
	}
}

func TestSecondInstanceDataDir(t *testing.T) {
	dir := t.TempDir()
	if !sameDataDir(dir, filepath.Base(dir), filepath.Dir(dir)) || sameDataDir(dir, t.TempDir(), "") {
		t.Fatal("second instance must resolve its own working directory and match the current profile")
	}
}

func TestCampTrayArguments(t *testing.T) {
	for _, option := range []string{"--camp-tray", "--camp-tray=true", "--camp-tray=false"} {
		flags := flag.NewFlagSet("test", flag.ContinueOnError)
		dir, launch, region, protected, steam, err := parseLauncherArgs(flags, []string{"--data-dir", "fixture", option})
		if err != nil || dir != "fixture" || launch || steam || protected || region != "" || trayRequested(flags) != (option != "--camp-tray=false") {
			t.Fatal("tray relaunch must not launch the game", err)
		}
	}
}

func TestLauncherRegionArguments(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		region  string
		launch  bool
		invalid bool
	}{
		{nil, "", false, false},
		{[]string{"--launch-game"}, "cn", true, false},
		{[]string{"--region=jp", "--launch-game"}, "jp", true, false},
		{[]string{"--region", "jp"}, "jp", false, false},
		{[]string{"--region", "bili"}, "bili", false, false},
		{[]string{"--region=tw", "--launch-game"}, "tw", true, false},
		{[]string{"--region", "intl", "--from-steam"}, "intl", true, false},
		{[]string{"--region=en", "--launch-game"}, "intl", true, false},
		{[]string{"--region=kr", "--from-steam"}, "kr", true, false},
		{[]string{"--region="}, "", false, true},
		{[]string{"--region=", "--from-steam"}, "", true, true},
		{[]string{"--region=xx"}, "xx", false, true},
	} {
		_, launch, region, _, _, err := parseLauncherArgs(flag.NewFlagSet("test", flag.ContinueOnError), tc.args)
		if region != tc.region || launch != tc.launch || (err != nil) != tc.invalid {
			t.Errorf("%v: %q, %t, %v", tc.args, region, launch, err)
		}
	}
}

func TestProtectedLaunchArguments(t *testing.T) {
	_, launch, region, protected, fromSteam, err := parseLauncherArgs(flag.NewFlagSet("test", flag.ContinueOnError), []string{"--region", "jp", "--launch-protected", "--from-steam"})
	if err != nil || !launch || !protected || !fromSteam || region != "jp" {
		t.Fatal(launch, region, protected, fromSteam, err)
	}
	_, launch, region, protected, fromSteam, err = parseLauncherArgs(flag.NewFlagSet("test", flag.ContinueOnError), []string{"--region", "cn", "--launch-protected", "--from-steam"})
	if err != nil || !launch || !protected || !fromSteam || region != "cn" {
		t.Fatal(launch, region, protected, fromSteam, err)
	}
	_, launch, region, protected, fromSteam, err = parseLauncherArgs(flag.NewFlagSet("test", flag.ContinueOnError), []string{"--launch-protected"})
	if err != nil || !launch || !protected || fromSteam || region != "cn" {
		t.Fatal(launch, region, protected, fromSteam, err)
	}
	_, _, _, _, _, err = parseLauncherArgs(flag.NewFlagSet("test", flag.ContinueOnError), []string{"--region", "xx", "--launch-protected"})
	if err == nil {
		t.Fatal("accepted invalid protected launch region")
	}
}
