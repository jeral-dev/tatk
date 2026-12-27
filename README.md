# Takt

Reproductor de música retro en terminal para Windows escrito en Go (`CGO_ENABLED=0`) con TUI en Bubble Tea, reproducción local offline y soporte opcional para YouTube Music.

## Instalación (recomendada)

1. Descarga `Takt-Setup-1.0.0.exe` desde el [Release v1.0.0](https://github.com/jeral-dev/tatk/releases/tag/v1.0.0).
2. Ejecuta el instalador (instala por usuario en `%LocalAppData%\Takt`, sin requerir permisos de administrador).
3. Marca la tarea opcional si quieres descargar/colocar `yt-dlp` y `ffmpeg` en `%LocalAppData%\Takt\bin`.
4. Si tras instalar dependencias el acceso directo no las detecta al instante, cierra sesión o reinicia Windows/Explorer para refrescar el entorno.

> No necesitas tener Go instalado para usar o instalar Takt; los binarios `takt_x64.exe` y `takt_x32.exe` ya son autónomos.

## Verificación de integridad

Los binarios del release incluyen `checksums.txt` con sus hashes SHA-256:

```powershell
Get-FileHash .\takt_x64.exe -Algorithm SHA256
Get-FileHash .\takt_x32.exe -Algorithm SHA256
