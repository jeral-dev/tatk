//go:build !windows

package discordrpc

import (
	"errors"
	"io"
)

func dialDiscordPipe() (io.ReadWriteCloser, error) {
	return nil, errors.New("discordrpc: IPC de Discord solo disponible en Windows")
}
