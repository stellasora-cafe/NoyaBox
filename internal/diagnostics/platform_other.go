//go:build !windows

package diagnostics

func platform(object, Snapshot)            {}
func protect([]byte, bool) ([]byte, error) { return nil, ErrInvalid }

func samplePlatform() object { return object{} }
