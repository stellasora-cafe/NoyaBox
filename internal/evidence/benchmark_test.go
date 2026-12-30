package evidence

import (
	"context"
	"testing"
)

func BenchmarkPatchProgress(b *testing.B) {
	ctx, _ := Track(context.Background(), NewPatch("cn", []string{"disc"}))
	b.ReportAllocs()
	for b.Loop() {
		Change(ctx, func(p *Patch) { p.Hotfix = 1 })
	}
}
