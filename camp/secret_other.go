//go:build !windows

package camp

import "errors"

func protect([]byte, bool) ([]byte, error) {
	return nil, errors.New("旅人营地授权仅适用于 Windows")
}
