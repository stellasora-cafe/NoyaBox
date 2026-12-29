// SPDX-License-Identifier: MIT
// Package evidence contains bounded observations of NoyaBox operations.
// No error message, response, directory, file or resource identifier is a field.
package evidence

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
)

type Build struct {
	Game     string `json:"game"`
	Client   string `json:"client"`
	Resource string `json:"resource"`
}

var version = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,4}){1,3}$`)

// Public resource stamps use YYMMDDHHmm. Never accept a generic decimal ID.
var resource = regexp.MustCompile(`^[2-4][0-9](0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])([01][0-9]|2[0-3])[0-5][0-9]$`)

func safe(s string, r *regexp.Regexp) string {
	if r.MatchString(s) {
		return s
	}
	return "unknown"
}
func Public(game, client, res string) Build {
	return Build{safe(game, version), safe(client, version), safe(res, resource)}
}
func (b Build) valid() bool { return b == Public(b.Game, b.Client, b.Resource) }
func one(v, a string) bool  { return slices.Contains(strings.Fields(a), v) }

const phases = "inspect select manifest download import version residual backup original cache merge hotfix write verify restore repair_pre repair_base repair_post availability"
const reasons = "none missing_package bad_length unavailable invalid_manifest signature mismatch lookup stale_patch no_backup changed_original missing_original cache_error merge_failed hotfix_failed write_failed verify_failed repair_failed read_failed bad_import no_candidates unchanged preload waiting_update unpublished maintenance no_modules unknown"
const httpClasses = "none 2xx 3xx 404 429 4xx 5xx other dns connect timeout io cancelled"
const checks = "unknown pass fail partial"

// CN slots: disc, standing, avg, gacha, icons, live2d. JP slots: text, fonts, UI.
// Per-module counts distinguish empty selections from unchanged and written files.
type Counts struct {
	Candidates int `json:"candidates"`
	Missing    int `json:"missing"`
	Present    int `json:"present"`
	Written    int `json:"written"`
	Restored   int `json:"restored"`
}
type Patch struct {
	Local    Build     `json:"local"`
	Remote   Build     `json:"remote"`
	Package  Build     `json:"package"`
	Revision int       `json:"revision"`
	Hotfix   int       `json:"hotfix"`
	Probe    string    `json:"probe"`
	Lookup   string    `json:"lookup"`
	Manifest string    `json:"manifest_http"`
	Parts    string    `json:"parts_http"`
	Source   string    `json:"source"`
	Stage    string    `json:"stage"`
	Reason   string    `json:"reason"`
	Before   string    `json:"before"`
	After    string    `json:"after"`
	Repair   string    `json:"repair"`
	Selected int       `json:"selected"`
	Targets  int       `json:"targets"`
	Counts   Counts    `json:"counts"`
	Modules  [6][5]int `json:"modules"`
}

func NewPatch(region string, ids []string) Patch {
	b := Public("", "", "")
	p := Patch{Local: b, Remote: b, Package: b, Probe: "unknown", Lookup: "none", Manifest: "none", Parts: "none", Source: "none", Stage: "inspect", Reason: "none", Before: "unknown", After: "unknown", Repair: "unknown"}
	names := []string{"disc", "standing", "avg", "gacha", "icons", "live2d"}
	if region == "jp" {
		names = []string{"core_text", "fonts_builtin", "ui_art"}
	}
	for _, id := range ids {
		if i := slices.Index(names, id); i >= 0 {
			p.Selected |= 1 << i
		}
	}
	return p
}
func (p Patch) Valid(region string) bool {
	maxMask := 63
	if region == "jp" {
		maxMask = 7
	}
	if !one(region, "cn bili jp") || p.Selected < 0 || p.Selected > maxMask || p.Targets < 0 || p.Targets > maxMask {
		return false
	}
	for i, row := range p.Modules {
		for _, n := range row {
			if n < 0 || n > 65535 || i >= 3 && region == "jp" && n != 0 {
				return false
			}
		}
	}
	c := p.Counts
	for _, n := range []int{c.Candidates, c.Missing, c.Present, c.Written, c.Restored} {
		if n < 0 || n > 65535 {
			return false
		}
	}
	return p.Local.valid() && p.Remote.valid() && p.Package.valid() && p.Revision >= 0 && p.Revision <= 1024 && p.Hotfix >= 0 && p.Hotfix <= 65535 &&
		one(p.Probe, "unknown match maintenance update") && one(p.Lookup, "none empty next_missing cached adjacent verified invalid signature mismatch error") && one(p.Manifest, httpClasses) && one(p.Parts, httpClasses) && one(p.Source, "none cache adjacent online offline static") && one(p.Stage, phases) && one(p.Reason, reasons) && one(p.Before, checks) && one(p.After, checks) && one(p.Repair, checks)
}
func (p Patch) Blocked() bool {
	return p.Selected != 0 && p.Probe == "match" && p.Local.Game != "unknown" && p.Local.Client != "unknown" && p.Remote.Game == p.Local.Game && p.Remote.Client == p.Local.Client &&
		(p.Remote.Resource == "unknown" || p.Local.Resource == p.Remote.Resource) &&
		((p.Reason == "missing_package" && p.Parts == "404" || p.Reason == "bad_length" && p.Parts == "2xx") && p.Revision > 0 && p.Package.Game == p.Local.Game && p.Package.Client == p.Local.Client && p.Source == "none" ||
			(p.Reason == "signature" || p.Reason == "mismatch") && p.Manifest == "2xx" && p.Lookup == p.Reason)
}
func (p Patch) Failed() bool {
	if p.Probe == "maintenance" || p.Probe == "update" || p.Selected == 0 {
		return false
	}
	switch p.Stage {
	case "original":
		return one(p.Reason, "changed_original missing_original no_backup")
	case "residual":
		return one(p.Reason, "stale_patch no_backup")
	case "backup":
		return p.Reason == "no_backup"
	case "merge":
		return p.Reason == "merge_failed"
	case "write":
		return p.Reason == "write_failed"
	case "verify":
		return p.Reason == "verify_failed" && p.After == "fail"
	case "cache":
		return p.Reason == "cache_error"
	case "repair_pre", "repair_post":
		return p.Reason == "repair_failed" && p.Repair == "fail"
	case "select":
		return one(p.Reason, "signature mismatch") && p.Manifest == "2xx" && p.Lookup == p.Reason
	case "download":
		return (p.Reason == "missing_package" && p.Parts == "404" || p.Reason == "bad_length" && p.Parts == "2xx") && p.Revision > 0
	}
	return false
}

// PatchError freezes the operation at the failing step. The original cause
// is only for the existing local UI and errors.Is/As, never part of a bundle.
type PatchError struct {
	Evidence Patch
	cause    error
}

func (e *PatchError) Error() string { return e.cause.Error() }
func (e *PatchError) Unwrap() error { return e.cause }
func WrapFailure(ctx context.Context, err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	t, _ := ctx.Value(contextKey{}).(*Trace)
	if t == nil {
		return err
	}
	return &PatchError{Evidence: t.Snapshot(), cause: err}
}

type contextKey struct{}
type Trace struct {
	mu   sync.Mutex
	data Patch
}

func Track(ctx context.Context, p Patch) (context.Context, *Trace) {
	t := &Trace{data: p}
	return context.WithValue(ctx, contextKey{}, t), t
}
func (t *Trace) Snapshot() Patch { t.mu.Lock(); defer t.mu.Unlock(); return t.data }
func Change(ctx context.Context, edit func(*Patch)) {
	t, _ := ctx.Value(contextKey{}).(*Trace)
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	edit(&t.data)
}
func Mark(ctx context.Context, stage, reason string) {
	Change(ctx, func(p *Patch) { p.Stage = stage; p.Reason = reason })
}
func (p *Patch) Count(slot, field, n int) {
	if field < 0 || field >= 5 {
		return
	}
	c := &p.Counts
	x := []*int{&c.Candidates, &c.Missing, &c.Present, &c.Written, &c.Restored}[field]
	*x = min(65535, *x+n)
	if slot < 0 || slot >= 6 {
		return
	}
	p.Targets |= 1 << slot
	p.Modules[slot][field] = min(65535, p.Modules[slot][field]+n)
}
