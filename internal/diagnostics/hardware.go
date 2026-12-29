// SPDX-License-Identifier: MIT
package diagnostics

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

//go:embed models.json
var modelData []byte
var models = map[string]map[string]string{}

func init() {
	var list map[string][]string
	if json.Unmarshal(modelData, &list) != nil {
		panic("invalid model catalog")
	}
	for vendor, names := range list {
		models[vendor] = map[string]string{}
		for _, name := range names {
			models[vendor][name] = name
		}
	}
}

var intelClock = regexp.MustCompile(` (CPU )?@ [0-9][.][0-9]{2}GHz$`)

func model(vendor, v string) string {
	if len(v) > 128 {
		return Unknown
	}
	v = strings.NewReplacer("(R)", "", "(TM)", "", "(tm)", "", "®", "", "™", "").Replace(v)
	for _, c := range v {
		if c < 32 || c > 126 {
			return Unknown
		}
	}
	v = strings.Join(strings.Fields(v), " ")
	if vendor == "cpu" {
		v = intelClock.ReplaceAllString(v, "")
		for _, prefix := range []string{"11th Gen ", "12th Gen ", "13th Gen ", "14th Gen "} {
			v = strings.TrimPrefix(v, prefix)
		}
		for _, suffix := range []string{" 4-Core Processor", " 6-Core Processor", " 8-Core Processor", " 12-Core Processor", " 16-Core Processor", " with Radeon Graphics", " w/ Radeon 780M Graphics", " w/ Radeon 890M", " w/ Radeon 880M", " w/ Radeon 760M Graphics", " with Radeon Vega Mobile Gfx", " w/ Radeon 680M Graphics"} {
			v = strings.TrimSuffix(v, suffix)
		}
	}
	if name := models[vendor][v]; name != "" {
		return name
	}
	return Unknown
}
func blank(k Kind) object {
	v := object{"arch": Unknown, "windows": Unknown, "build": Unknown, "cpu": object{"model": Unknown, "cores": Unknown, "threads": Unknown}, "ram_mib": Unknown, "gpus": []object{}, "gpu_scan": "unavailable", "renderer": Unknown, "render_slot": Unknown}
	if role := k.volume(); role != "" {
		v["volume"] = object{"role": role, "fs": Unknown, "drive": Unknown, "free_gib": Unknown, "capacity_gib": Unknown}
	}
	if k == Display || k == Stall {
		v["display"] = object{"width_px": Unknown, "height_px": Unknown, "dpi": Unknown}
	}
	return v
}

var probing = make(chan struct{}, 1)

var probe = probePlatform

func probePlatform(s Snapshot) object {
	select {
	case probing <- struct{}{}:
	default:
		return blank(s.Event.Kind)
	}
	out := make(chan object, 1)
	go func() {
		defer func() { <-probing }()
		v := blank(s.Event.Kind)
		platform(v, s)
		out <- v
	}()
	select {
	case v := <-out:
		return v
	case <-time.After(2 * time.Second):
		return blank(s.Event.Kind)
	}
}
