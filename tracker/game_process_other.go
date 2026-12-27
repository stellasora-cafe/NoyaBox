//go:build !windows

package tracker

import (
	"context"
	"errors"
)

var errGameWindows = errors.New("游戏内存读取仅支持 Windows")

func (*nativeGameSession) verifyCampPath(string) error { return errGameWindows }

func (nativeGameReader) Processes(context.Context) ([]Process, error)   { return nil, errGameWindows }
func (nativeGameReader) Open(context.Context, int) (gameSession, error) { return nil, errGameWindows }
