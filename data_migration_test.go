package noyabox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func migrationPaths(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	return filepath.Join(base, "ss-cafe-tool"), filepath.Join(base, "noyabox")
}

func TestLegacyDataDir(t *testing.T) {
	legacy, current := migrationPaths(t)
	check := func(want string) {
		t.Helper()
		if path, err := LegacyDataDir(current); err != nil || path != want {
			t.Fatalf("LegacyDataDir = %q, %v, want %q", path, err, want)
		}
	}
	check("")
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := os.Mkdir(filepath.Join(legacy, "tracker"), 0700); err != nil {
		t.Fatal(err)
	}
	check(legacy)
	if err := os.Mkdir(current, 0700); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := MigrateDataDir(t.Context(), legacy, current); !errors.Is(err, os.ErrExist) {
		t.Fatalf("must not replace even an empty destination: %v", err)
	}
}

func TestMigrationDoesNotReplaceLateDestination(t *testing.T) {
	stage, current := migrationPaths(t)
	for _, dir := range []string{stage, current} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.Stat(current)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishDataDir(stage, current); err == nil {
		t.Fatal("commit replaced a destination created while copying")
	}
	if after, err := os.Stat(current); err != nil || !os.SameFile(before, after) {
		t.Fatalf("destination changed: %v", err)
	}
}

func TestMigrationRejectsUnrelatedDirectories(t *testing.T) {
	legacy, current := migrationPaths(t)
	base := filepath.Dir(legacy)
	for _, pair := range [][2]string{
		{"ss-cafe-tool", "noyabox"},
		{filepath.Join(base, "other"), current},
		{legacy, filepath.Join(base, "other")},
		{legacy, filepath.Join(t.TempDir(), "noyabox")},
		{current, legacy},
	} {
		if err := MigrateDataDir(t.Context(), pair[0], pair[1]); !errors.Is(err, os.ErrInvalid) {
			t.Errorf("unrelated paths %v: %v", pair, err)
		}
	}
}

func TestMigrateDataDir(t *testing.T) {
	legacy, current := migrationPaths(t)
	keep := []string{"stella-launcher-region", "tracker/123456.json", "补丁/备份/game.bin", "camp/profile/tracker/sync.json"}
	skip := []string{".stella-instance-state", "noyabox-consent.txt", "noyabox-diagnostic-consent", "noyabox-reports.bin", "noyabox-hardware-counted", "noyabox-events.json", "CAMP-CONSENT.TXT", "Camp/authorization.dat", "camp/.new-123"}
	stamp := time.Unix(1717000000, 0)
	for _, name := range append(keep, skip...) {
		path := filepath.Join(legacy, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := MigrateDataDir(t.Context(), legacy, current); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
		t.Fatalf("original still present after a successful migration: %v", err)
	}
	for _, name := range keep {
		path := filepath.Join(current, name)
		if b, err := os.ReadFile(path); err != nil || string(b) != name {
			t.Fatalf("missing data: %q, %v", name, err)
		}
		if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(stamp) {
			t.Errorf("timestamp not preserved for %q: %v", name, err)
		}
	}
	for _, name := range skip {
		if _, err := os.Lstat(filepath.Join(current, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected migrated credential/consent/state %q: %v", name, err)
		}
	}
	if path, err := LegacyDataDir(current); err != nil || path != "" {
		t.Fatalf("migration was offered a second time: %q, %v", path, err)
	}
}

func assertNoMigration(t *testing.T, legacy string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(legacy))
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(legacy) {
		t.Fatalf("unexpected destination or leftover temporary data: %v, %v", entries, err)
	}
}

func TestMigrationRejectsLinks(t *testing.T) {
	for name, link := range map[string]func(string, string) error{"symlink": os.Symlink, "hardlink": os.Link} {
		t.Run(name, func(t *testing.T) {
			legacy, current := migrationPaths(t)
			if err := os.Mkdir(legacy, 0700); err != nil {
				t.Fatal(err)
			}
			private := filepath.Join(t.TempDir(), "private")
			if err := os.WriteFile(private, []byte("private"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := link(private, filepath.Join(legacy, "link")); err != nil {
				t.Skip(err)
			}
			if err := MigrateDataDir(t.Context(), legacy, current); err == nil {
				t.Fatal("migration accepted a link")
			}
			assertNoMigration(t, legacy)
		})
	}
}

// Cancel deterministically between chunks of one file, without relying on a
// timer racing the disk.
type cancelDuringMigration struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *cancelDuringMigration) Err() error {
	c.checks++
	if c.checks == 8 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestMigrationCanceledDuringCopy(t *testing.T) {
	legacy, current := migrationPaths(t)
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(legacy, "backup")
	if err := os.WriteFile(path, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := MigrateDataDir(&cancelDuringMigration{Context: ctx, cancel: cancel}, legacy, current); !errors.Is(err, context.Canceled) {
		t.Fatalf("migration did not cancel: %v", err)
	}
	assertNoMigration(t, legacy)
	if info, err := os.Stat(path); err != nil || info.Size() != 1<<20 {
		t.Fatalf("source backup was changed: %v", err)
	}
}

// Inject a concurrent change at a specific on-disk boundary, without racing
// timers or adding hooks to the migration implementation.
type migrationChange struct {
	context.Context
	apply func() bool
}

func (c *migrationChange) Err() error {
	if c.apply != nil && c.apply() {
		c.apply = nil
	}
	return c.Context.Err()
}

func migrationWrite(t *testing.T, dir, name, data string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	// Force identical timestamps, so content checks are necessary.
	stamp := time.Unix(1717000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationChangeBeforeCommit(t *testing.T) {
	for _, location := range []string{"source", "stage", "destination"} {
		t.Run(location, func(t *testing.T) {
			legacy, current := migrationPaths(t)
			migrationWrite(t, legacy, "archive", "initial")
			migrationWrite(t, legacy, "camp/authorization.dat", "token")
			ctx := &migrationChange{Context: t.Context(), apply: func() bool {
				dirs, err := os.ReadDir(filepath.Dir(current))
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range dirs {
					if !strings.HasPrefix(d.Name(), ".noyabox-migrate-") {
						continue
					}
					stage := filepath.Join(filepath.Dir(current), d.Name())
					// The first copy has been closed and its timestamp restored.
					f, err := os.Stat(filepath.Join(stage, "archive"))
					if err != nil || f.ModTime().Unix() != 1717000000 {
						continue
					}
					switch location {
					case "stage":
						migrationWrite(t, stage, "archive", "changed")
					case "source":
						migrationWrite(t, legacy, "archive", "changed")
					case "destination":
						migrationWrite(t, current, "archive", "other")
					}
					return true
				}
				return false
			}}
			err := MigrateDataDir(ctx, legacy, current)
			if ctx.apply != nil || err == nil || errors.Is(err, ErrLegacyCleanup) {
				t.Fatalf("interrupted migration should not commit: %v", err)
			}
			want := "initial"
			if location == "source" {
				want = "changed"
			}
			if b, err := os.ReadFile(filepath.Join(legacy, "archive")); err != nil || string(b) != want {
				t.Errorf("lost original: %q, %v", b, err)
			}
			if b, err := os.ReadFile(filepath.Join(legacy, "camp", "authorization.dat")); err != nil || string(b) != "token" {
				t.Errorf("lost consent state: %q, %v", b, err)
			}
			if location == "destination" {
				if b, err := os.ReadFile(filepath.Join(current, "archive")); err != nil || string(b) != "other" {
					t.Fatalf("overwrote another profile: %q, %v", b, err)
				}
			} else {
				assertNoMigration(t, legacy)
			}
		})
	}
}

func TestMigrationPreservesChangesAfterCommit(t *testing.T) {
	legacy, current := migrationPaths(t)
	migrationWrite(t, legacy, "archive", "initial")
	migrationWrite(t, legacy, "camp/authorization.dat", "token")
	migrationWrite(t, legacy, "tracker/history", "kept")
	ctx := &migrationChange{Context: t.Context(), apply: func() bool {
		if _, err := os.Stat(current); err != nil {
			return false
		}
		migrationWrite(t, legacy, "archive", "changed")
		migrationWrite(t, legacy, "camp/authorization.dat", "fresh")
		migrationWrite(t, legacy, "tracker/new", "new")
		return true
	}}
	if err := MigrateDataDir(ctx, legacy, current); !errors.Is(err, ErrLegacyCleanup) {
		t.Fatalf("expected a warning about partial cleanup: %v", err)
	}
	for path, want := range map[string]string{
		filepath.Join(legacy, "archive"):                "changed",
		filepath.Join(legacy, "camp/authorization.dat"): "fresh",
		filepath.Join(legacy, "tracker/new"):            "new",
		filepath.Join(current, "archive"):               "initial",
		filepath.Join(current, "tracker/history"):       "kept",
	} {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%q = %q, %v, want %q", path, b, err, want)
		}
	}
	for _, path := range []string{filepath.Join(legacy, "tracker/history"), filepath.Join(current, "camp/authorization.dat")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected file %q: %v", path, err)
		}
	}
}

func TestMigrationDoesNotFollowReplacedDirectory(t *testing.T) {
	legacy, current := migrationPaths(t)
	backup := filepath.Join(legacy, "tracker")
	moved := filepath.Join(legacy, "moved")
	migrationWrite(t, backup, "archive", "same")
	ctx := &migrationChange{Context: t.Context(), apply: func() bool {
		if _, err := os.Stat(current); err != nil {
			return false
		}
		if err := os.Rename(backup, moved); err != nil {
			t.Fatal(err)
		}
		// The file ID, hash and timestamps are identical. Following this new
		// link would delete a file in a directory absent from the snapshot.
		if err := os.Symlink("moved", backup); err != nil {
			t.Skip(err)
		}
		return true
	}}
	if err := MigrateDataDir(ctx, legacy, current); !errors.Is(err, ErrLegacyCleanup) {
		t.Fatalf("expected a warning about a replaced directory: %v", err)
	}
	for _, dir := range []string{moved, filepath.Join(current, "tracker")} {
		if b, err := os.ReadFile(filepath.Join(dir, "archive")); err != nil || string(b) != "same" {
			t.Fatalf("%s: %q, %v", dir, b, err)
		}
	}
}
