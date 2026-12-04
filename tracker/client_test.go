package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveAssetPath(t *testing.T) {
	outputDir := t.TempDir()
	cover := strings.Repeat("a", 64) + ".webp"
	writeFixture(t, filepath.Join(outputDir, "calendar", "images", cover))
	for _, test := range []struct {
		url  string
		path string
	}{
		{"app://calendar/" + cover + "?v=123", "calendar/images/" + cover},
		{"app://calendar/example.webp?v=123", "assets/calendar/example.webp"},
		{"app://assets/travelers/12.png", "assets/travelers/12.png"},
		{"app://travelers/./%E6%98%9F.png?v=1#cover", "assets/travelers/星.png"},
		{"app://assets/../outside", ""},
		{"app://calendar/%2e%2E%2foutside", ""},
		{"app://%2e%2e/outside", ""},
		{"app://assets/%5c..%5coutside", ""},
		{"app://assets/C:/outside", ""},
		{"app://assets/..%20/outside", ""},
		{"app://assets//outside", ""},
		{"app://assets/%00.png", ""},
		{"app://assets/", ""},
		{"https://example.test/image.png", ""},
	} {
		t.Run(test.url, func(t *testing.T) {
			got, ok := ResolveAssetPath(outputDir, test.url)
			if test.path == "" {
				if ok || got != "" {
					t.Fatalf("accepted invalid path %q", got)
				}
				return
			}
			if want := filepath.Join(outputDir, filepath.FromSlash(test.path)); !ok || got != want {
				t.Fatalf("got %q (%v), want %q", got, ok, want)
			}
		})
	}
}

func writeFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
