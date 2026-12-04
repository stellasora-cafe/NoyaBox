//go:build !windows

package tracker

import (
	"context"
	"errors"
)

var errGameWindows = errors.New("游戏内存读取仅支持 Windows")

func (nativeGameReader) Processes(context.Context) ([]Process, error)   { return nil, errGameWindows }
func (nativeGameReader) Open(context.Context, int) (gameSession, error) { return nil, errGameWindows }
