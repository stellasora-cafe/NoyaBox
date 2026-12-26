package main

import (
	"flag"
	"testing"
)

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
