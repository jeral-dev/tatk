//go:build windows

package discordrpc

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// dialDiscordPipe prueba los pipes IPC locales de Discord en orden.
func dialDiscordPipe() (io.ReadWriteCloser, error) {
	var lastErr error
	for i := 0; i < 10; i++ {
		path := fmt.Sprintf(`\\.\pipe\discord-ipc-%d`, i)
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err == nil {
			return f, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("discordrpc: Discord no está disponible")
	}
	return nil, lastErr
}
