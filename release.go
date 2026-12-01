//go:build !devbuild

package portable

const DevBuild = false

func Prepare() (func(), error) { return func() {}, nil }
