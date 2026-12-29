# Takt

Reproductor de música retro para terminal en Windows, escrito en Go puro (`CGO_ENABLED=0`).
Reproduce MP3, OGG y FLAC, lee carátulas de los tags, dibuja portadas con half-blocks y
ofrece una TUI sobria con menú inicial, cabecera limpia, bordes finos redondeados,
Albums, Songs, cola, Ajustes, temas JSON en `addons/` y barra de transporte. Incluye
soporte completo de ratón, portada enmarcada, controles grandes centrados y soporte opcional de
YouTube Music (búsqueda, reproducción vía extractor y miniaturas), manteniendo el modo local
offline como camino principal.

## Novedades v1.0.1

- **Discord Rich Presence** opcional (`discord_rpc_enabled`, activado/desactivado desde Ajustes):
  muestra la pista en reproducción con título, artista, timestamps y portada HTTPS, usando el
  asset `logo` de Takt sin texto extra; se limpia al pausar o cerrar y nunca bloquea la
  reproducción si Discord no está abierto.
  El ID de app puede sobreescribirse con `TAKT_DISCORD_CLIENT_ID`.
- **Resolución centralizada de binarios**: `yt-dlp` y `ffmpeg` se buscan en la ruta configurada,
  `%LocalAppData%\Takt\bin`, `<carpeta de takt.exe>\bin` y `PATH`. Ajustes muestra la ruta
  detectada o `No encontrado` para cada binario.
- **Ubicación de ffmpeg** editable en Ajustes (`ffmpeg_path` en `config.json`, admite comillas y
  variables `%VAR%`/`$VAR`; vacío = detección automática).
- Las llamadas a `yt-dlp` usan `--ffmpeg-location` con la ruta resuelta de `ffmpeg` para no
  depender del `PATH` heredado; los errores distinguen binario ausente/ruta inválida de fallo de
  ejecución del proceso.

## Requisitos

- Windows (x86 o x64); se recomienda Windows Terminal por ANSI/TrueColor y eventos de ratón.
- Go 1.27.5 o superior para compilar (`CGO_ENABLED=0`, compatible con `386` y `amd64`).
- Opcional para YouTube Music: `yt-dlp` (o ruta/comando configurado en Ajustes) y `ffmpeg`
  para reproducir streams WebM/Opus, M4A/AAC y HLS (`m3u8`). Si no están en `PATH`, Takt también
  los busca en `%LocalAppData%\Takt\bin`, `<carpeta de takt.exe>\bin` o la ruta configurada en
  Ajustes.

## Menú inicial

Al abrir Takt aparece una pantalla de bienvenida a pantalla completa con fondo oscuro:
logo **TAKT** en bloque y color morado lavanda (`#9d7cff`), subtítulo, frase de bienvenida, botón
**Iniciar** centrado y créditos al pie (`Creado por Jeral Liriano` · `Takt v1.0.1 · Go ·
Bubble Tea · MP3 / OGG / FLAC`). Pulsa `Enter`, `Espacio` o haz clic en **Iniciar** para entrar
al reproductor; `Ctrl+C` sale.

## Estructura del proyecto

```text
takt/
├─ .gitignore
├─ go.mod
├─ go.sum
├─ README.md
├─ cmd/takt/main.go               # Punto de entrada, carga de config y cableado
├─ docs/CONTEXT.md                # Fuente de verdad de decisiones, API y atajos
├─ dist/                          # Binarios compilados (ignorados en Git)
├─ internal/
│  ├─ artwork/                    # Renderizado half-blocks y caché LRU
│  ├─ audio/                      # Motor beep/v2, cola, RMS y Snapshot()
│  ├─ config/                     # config.json, biblioteca y temas en addons/
│  ├─ library/                    # Escáner local, metadatos, duración y covers
│  ├─ source/                     # Contrato base y fuente YouTube Music (ytmusic/)
│  └─ ui/                         # Bubble Tea / Lipgloss, menú, cola, Ajustes, ratón
```

## Biblioteca: estructura de `Música\Takt`

Takt usa la carpeta **Música** de Windows (KnownFolder) y crea/lee `Música\Takt`
(puede estar redirigida, p. ej. a OneDrive), o la ruta personalizada configurada en Ajustes
(`library_dir`). Además escanea automáticamente `Música\Downloads` como raíz adicional (con el
mismo criterio de álbumes, sin duplicar pistas si esa carpeta ya está incluida en la biblioteca),
para ver las descargas sin cambiar de directorio. La ruta exacta y los álbumes se muestran en la UI.

```text
Música\
└─ Takt\
   ├─ cover.jpg                 # opcional: portada de pistas sueltas en la raíz
   ├─ Tema suelto.mp3           # archivos en la raíz -> álbum "Sin álbum"
   ├─ Album A\
   │  ├─ cover.jpg              # opcional (o cover.jpeg / cover.png): portada de carpeta
   │  ├─ 01 - Primer tema.mp3
   │  ├─ 02 - Segundo tema.ogg
   │  └─ 03 - Tercer tema.flac
   └─ Album B\
      ├─ cover.png
      └─ 01 - Otro tema.mp3
```

- Cada subcarpeta de `Música\Takt` es un álbum; los archivos sueltos en la raíz van a `Sin álbum`.
- Formatos soportados: `.mp3`, `.ogg` (Vorbis) y `.flac` (FLAC sin pérdida; la duración se lee
  de `STREAMINFO` y las etiquetas Vorbis/portada embebida del propio FLAC).
- Carátula: la embebida en el tag tiene prioridad; si falta, se busca `cover.jpg`, `cover.jpeg` o
  `cover.png` en la carpeta de la pista (sin distinguir mayúsculas/minúsculas). Si la carátula
  embebida no se puede decodificar, se usa la de carpeta como respaldo.
- La portada se muestra a la izquierda, dentro de un marco titulado **PORTADA** y alineada a
  toda la altura disponible (interior 2:1 que crece con la terminal) para dar más resolución a
  las imágenes; a su derecha quedan **Albums** y **Songs** con toda la altura y separación
  uniforme, sin invadir el transporte, para la pista que suena o, si no hay reproducción, para
  la pista/álbum seleccionado en la lista. También se muestra durante la búsqueda y al cambiar de
  álbum; no aparece en terminales demasiado pequeños (menos de 76 columnas o poca altura) ni
  cuando están abiertos la cola, Ajustes o la búsqueda remota.
- Configuración: `%APPDATA%\takt\config.json` con escritura atómica (volumen, última pista/álbum,
  shuffle, repetición de una canción `repeat_one`, tema activo, `library_dir`, `ffmpeg_path`,
  `discord_rpc_enabled` y ajustes `yt_music_*`).

## Temas y `addons/`

Takt resuelve y crea automáticamente la carpeta `addons/` junto a `config.json`
(`%APPDATA%\takt\addons\`), con respaldo en `<LibraryDir>/addons` si aplica.

- El tema `default` conserva intacta la paleta ANSI 256 original (azul acero, violeta, ámbar,
  verde salvia, bordes finos redondeados `╭─ Título ─╮`).
- Para añadir paquetes de colores, coloca archivos `.json` en `addons/` con el esquema validado:

```json
{
  "name": "Nombre del tema",
  "author": "Autor",
  "bg": "#000000",
  "fg": "#F5F5F5",
  "accent": "#C18FFF",
  "secondary": "#739E92",
  "border": "#2A2A2A"
}
```

- Los archivos JSON malformados, incompletos, con colores hex inválidos o con el id reservado
  `default` se ignoran con aviso en la UI y en el modal, sin provocar pánico.
- Al cambiar de tema en Ajustes se aplica vista previa inmediata; `Esc` revierte y guardar
  persiste en `config.json`.

## Fuentes remotas: YouTube Music

- `internal/source` define el contrato base desacoplado (`Source`, `TrackRef`, `SearchQuery`,
  `StreamInfo`, `Capabilities`, `PlaylistProvider`) manteniendo el modo local offline como
  camino principal.
- `internal/source/ytmusic` implementa **YouTube Music** usando un extractor externo opcional
  (`yt-dlp` por defecto, configurable) para búsqueda y resolución de streams, con caché TTL en
  memoria/disco para búsquedas y miniaturas. Está **desactivado por defecto**
  (`yt_music_enabled = false` en `config.json`).
- En **Ajustes** (`o`) se puede activar/desactivar YouTube Music, editar el comando extractor y
  limpiar la caché remota (memoria y miniaturas). `Guardar y aplicar` persiste
  `yt_music_enabled` y `yt_music_extractor` y recrea la fuente si cambia el extractor.
- Con YouTube Music activado, `y` abre la búsqueda remota (reemplaza el área principal sin
  portada encima). Escribe la consulta y pulsa `Enter` para buscar; navega con flechas,
  `PgUp`/`PgDn`, `Home`/`End`; `Enter` o doble clic resuelve y reproduce la pista; `Esc` cancela
  edición o cierra el panel.
- Formatos remotos soportados: MP3, OGG Vorbis, FLAC y WAV directos (se descargan a un temporal
  que se elimina al cerrar el stream). WebM/Opus, M4A/AAC/MP4 y HLS (`m3u8`) usan `ffmpeg`
  (si está en `PATH`) para convertir a WAV/PCM temporal (44.1 kHz, estéreo, `pcm_s16le`)
  respetando las cabeceras HTTP y borrando los temporales al cerrar o si falla.
- Errores claros en el panel remoto (fila `!` persistente sobre los resultados) y en la barra de
  estado: HTTP 403, stream caducado (`ExpiresAt`), falta de `ffmpeg`, formato no soportado,
  extractor ausente o fallo de red. No hay reintentos en bucle ni se dibuja la portada encima;
  los layouts degradados `<76`/`<48` columnas siguen mostrando el mensaje sin desbordarse. Un
  fallo remoto nunca detiene ni pausa la pista/cola local activa. Las URLs remotas no se
  persisten en `config.json`.
- La reproducción remota no modifica la selección local (`last_album`/`last_track`); si falla la
  resolución o la decodificación se mantiene la pista/cola local en curso. **Spotify** queda
  fuera de alcance por ahora.
- **Descarga local** (`d` o botón `↓` de la barra): descarga en segundo plano la pista de
  YouTube Music seleccionada en el panel o, si no está abierto, la pista remota activa, como
  MP3 en `<Música>\Downloads` usando `yt-dlp` y `ffmpeg` (`libmp3lame -q:a 2`). El nombre se
  sanea para Windows (`Título - Artista.mp3`, sin caracteres prohibidos, controles, nombres
  reservados ni separadores); estado breve `Descargando`/`Descargada`/`Error`, sin bloquear
  `Snapshot()` ni detener el audio actual, y al terminar se refresca la biblioteca local
  (la carpeta `Música\Downloads` ya forma parte de las raíces escaneadas).
- **Favoritos** (`f` o botón `★`): añade o quita la pista remota seleccionada/activa en
  `%APPDATA%\takt\favorites.json` (escritura atómica; claves `id`, `title`, `artist`,
  `duration`, `thumbnail`, `url`). `v` abre directamente la lista virtual **Favoritos** desde
  la vista principal (o la cola) y también dentro del panel remoto;
  `Enter` o `p` (o el botón/clic **▶ Play Favoritos**) encola toda la lista y la reproduce
  automáticamente una pista tras otra, precargando el resto para la auto-avanzada y usando la
  cancelación y el respaldo 403 existentes. Dentro de Favoritos, `f` quita la seleccionada.
- **Recarga local** (`r`, clic en la cabecera o botón `↻`): reescanea en segundo plano las
  carpetas locales, quita álbumes/canciones borrados y añade los nuevos sin detener la
  reproducción actual; si desaparece la pista o el álbum seleccionado, los cursores se ajustan
  a un índice seguro. La descarga también lanza esta recarga al finalizar.
- **Repetir una canción en bucle** (`l` o botón `Bucle` del transporte): repite indefinidamente
  la pista actual al terminar, tanto en local (MP3/OGG/FLAC) como en streaming de YouTube Music
  (incluida la cola de Favoritos); `n`/`b` siguen cambiando de pista manualmente. El estado se
  muestra en el transporte (`Bucle: ON/OFF` y en la cola) y se persiste como `repeat_one` en
  `config.json`.

## Ratón

- **Clic** en una fila de Albums, Songs o Queue: enfoca el panel y selecciona la fila.
- **Doble clic** en una fila: reproduce la canción seleccionada (o la primera del álbum).
- **Rueda** sobre Albums/Songs/Queue/búsqueda remota/Ajustes: desplaza la selección; sobre el
  transporte: ajusta el volumen (±5 %).
- **Clic** en `Anterior`, `Pausa`/`Reproducir` o `Siguiente`: controles centrados del transporte.
- **Clic** en `Cola`, `Aleatorio`, `Bucle` o `Ajustes`: abre/cierra modales, alterna shuffle o
  repite la pista actual en bucle.
- **Clic** en `★`, `↓` o `↻` del transporte: alternar favorito, descargar la pista remota
  activa/seleccionada o recargar la biblioteca local en segundo plano; clic en la cabecera
  también recarga.
- **Clic o arrastre** en la barra de progreso: busca la posición correspondiente.
- **Clic** en la fila de búsqueda (`/`): activa la edición del filtro del panel.
- En la **búsqueda remota**: clic en la caja de búsqueda activa la edición; clic en una fila la
  selecciona y doble clic la reproduce. En la vista **Favoritos**, clic en una fila la selecciona,
  doble clic reproduce la lista desde ella y clic en `▶ Play Favoritos` reproduce toda la lista.
- En **Ajustes**: clic en filas o en las mitades `[-/+]` del volumen ajusta el valor; las filas
  de YouTube Music, Extractor, Ubicación de ffmpeg, Discord Rich Presence y Limpiar caché remota
  responden a clic/Enter.
- En el menú inicial: **clic** en `Iniciar` (o `Enter`/`Espacio`) entra al reproductor.

## Compilación

Desde PowerShell (Windows):

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"

$env:GOARCH = "386"
go build -o dist/takt_x32.exe ./cmd/takt

$env:GOARCH = "amd64"
go build -o dist/takt_x64.exe ./cmd/takt
```

Equivalentes en un shell tipo Bash/Git Bash:

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=386 go build -o dist/takt_x32.exe ./cmd/takt
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/takt_x64.exe ./cmd/takt
```

Ejecutar:

```powershell
.\dist\takt_x32.exe   # Windows x86 (32 bits); también corre en Windows x64
.\dist\takt_x64.exe   # Windows x64
```

Verificación y pruebas:

```powershell
go test ./... -count=1
go vet ./...
$env:GOARCH = "386"; go test ./... -count=1
$env:GOARCH = "386"; go vet ./...
```

## Instalador

El instalador para Windows se compila con Inno Setup 6 (`ISCC.exe`):

```powershell
.\installer\build.ps1
```

El script detecta la arquitectura (`auto`, `x64` o `x32`), descarga el binario del Release
`v1.0.1`, verifica su SHA-256 contra `dist/checksums.txt` (con fallback local si el Release aún
no está publicado) y genera `dist/Takt-Setup-1.0.1.exe`.

## Atajos de teclado

### Globales

- `Ctrl+C`: salir.
- `Espacio`: play/pausa; si está detenido y no hay pista actual, reproduce la selección.
- `Enter`: reproducir la canción seleccionada (en la cola, reproduce la pista seleccionada y la cierra).
- `n` o `]`: pista siguiente.
- `b` o `[`: pista anterior.
- `←` o `,`: retroceder 5 segundos.
- `→` o `.`: avanzar 5 segundos.
- `-` o `_`: bajar volumen 5 %.
- `+` o `=`: subir volumen 5 %.
- `s`: activar/desactivar shuffle.
- `l`: activar/desactivar la repetición en bucle de la canción actual (local o remota).
- `q`: abrir/cerrar la vista de cola.
- `o`: abrir/cerrar Ajustes.
- `y`: abrir la búsqueda remota de YouTube Music (si está activada).
- `v`: abrir la lista virtual **Favoritos** (desde la vista principal, la cola o el panel remoto).
- `d`: descargar en segundo plano la pista de YouTube Music seleccionada/activa a
  `<Música>\Downloads`.
- `f`: añadir/quitar la pista de YouTube Music seleccionada/activa de Favoritos.
- `r`: recargar la biblioteca local en segundo plano (quita borrados y añade nuevos).
- `/`: iniciar búsqueda en el panel enfocado.
- `Esc`: cerrar búsqueda y limpiar su filtro (en la cola o Ajustes, cerrar el modal).
- `Tab` / `Shift+Tab`: cambiar entre los paneles Albums y Songs (en terminal estrecha alterna el panel visible).

### Listas (Albums, Songs y cola)

- `↑` / `k`: subir.
- `↓` / `j`: bajar.
- `PgUp` / `PgDn`: página arriba / abajo.
- `Home` / `g`: inicio de la lista.
- `End` / `G`: final de la lista.

### Búsqueda

- Texto imprimible (incluido `Espacio`): añade al filtro del panel enfocado.
- `Backspace`: borra el último carácter.
- `Ctrl+U`: limpia el filtro.
- `Enter`: confirma la búsqueda y sale del modo edición (mantiene el filtro).
- `Esc`: sale del modo edición y limpia el filtro.
- `↑` / `↓`, `PgUp` / `PgDn`, `Home` / `End`: navegan por los resultados.
- `Tab` / `Shift+Tab`: sale de la búsqueda y cambia de panel.

### Búsqueda remota (YouTube Music)

- `y`: abrir/cerrar el panel de búsqueda remota.
- Edición: texto (incluido `Espacio`), `Backspace`, `Ctrl+U` limpiar, `Enter` buscar, `Esc`
  salir de edición.
- Navegación: `↑`/`k`, `↓`/`j`, `PgUp`/`PgDn`, `Home`/`g`, `End`/`G`.
- `r`: repetir la búsqueda; `/`, `e` o `i`: volver a editar la consulta.
- `Enter` o doble clic: resolver y reproducir la pista seleccionada.
- `f`: añadir/quitar favorito; `d`: descargar la pista seleccionada; `l`: bucle de la pista
  actual.
- `v`: abrir la lista virtual **Favoritos** (con botón/`Enter`/`p` **Play** para encolar toda
  la lista; `f` quita la seleccionada; `v`/`Esc` vuelve/cierra).
- `Esc`/`y`/`q`: cerrar el panel cuando no se está editando.

### Vista de cola

- `↑` / `k`, `↓` / `j`, `PgUp` / `PgDn`, `Home` / `g`, `End` / `G`: navegar.
- `Enter`: reproducir la pista seleccionada sin alterar el orden de la cola.
- `q` / `Esc`: cerrar la cola.
- `s`: activar/desactivar shuffle.
- `l`: activar/desactivar la repetición en bucle de la canción actual.
- `Ctrl+C`: salir.

### Ajustes

- `o`: abrir Ajustes.
- `↑` / `k` y `↓` / `j`: mover selección.
- `←` / `h` y `→` / `l`: cambiar tema (vista previa inmediata) o volumen.
- `-` / `+`: ajustar volumen.
- `r`: recargar `addons/` en caliente.
- `Enter`: aplicar opción (alternar YouTube Music o Discord Rich Presence, editar ruta de
  biblioteca, extractor o ubicación de ffmpeg, limpiar caché remota, recargar, guardar/aplicar o
  cerrar).
- `Esc`: cerrar y revertir vista previa de tema (en edición de biblioteca, extractor o ffmpeg,
  cancelar edición).
- La guía completa de controles (teclado y ratón) se muestra al pie de Ajustes; el transporte
  ya no ocupa una fila con ella.
- `Ctrl+C`: salir.
