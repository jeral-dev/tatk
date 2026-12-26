# Takt

Reproductor de música retro para terminal en Windows, escrito en Go puro (`CGO_ENABLED=0`).
Reproduce MP3, OGG y FLAC, lee carátulas y letras de los tags, dibuja portadas con half-blocks y
ofrece una TUI sobria con menú inicial, cabecera limpia, bordes finos redondeados,
Albums, Songs, Lyrics, cola, Ajustes, temas JSON en `addons/` y barra de transporte. Incluye
soporte completo de ratón, portada enmarcada, controles grandes centrados y base arquitectónica
para fuentes remotas.

## Requisitos

- Windows (x86 o x64); se recomienda Windows Terminal por ANSI/TrueColor y eventos de ratón.
- Go 1.27.5 o superior para compilar (`CGO_ENABLED=0`, compatible con `386` y `amd64`).

## Menú inicial

Al abrir Takt aparece una pantalla de bienvenida a pantalla completa con fondo oscuro:
logo **TAKT** en bloque y color morado lavanda (`#9d7cff`), subtítulo, frase de bienvenida, botón
**Iniciar** centrado y créditos al pie (`Creado por Jeral Liriano` · `Takt v1.0.0 · Go ·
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
│  ├─ source/                     # Contrato base para fuentes locales/remotas
│  └─ ui/                         # Bubble Tea / Lipgloss, menú, cola, Ajustes, ratón
```

## Biblioteca: estructura de `Música\Takt`

Takt usa la carpeta **Música** de Windows (KnownFolder) y crea/lee `Música\Takt`
(puede estar redirigida, p. ej. a OneDrive), o la ruta personalizada configurada en Ajustes
(`library_dir`). La ruta exacta y los álbumes se muestran en la UI.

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
- La portada se muestra en la esquina inferior derecha, dentro de un marco titulado **PORTADA**
  y sin invadir el transporte, para la pista que suena o, si no hay reproducción, para la
  pista/álbum seleccionado en la lista. También se muestra durante la búsqueda y al cambiar de
  álbum; no aparece en terminales demasiado pequeños (menos de 76 columnas o poca altura) ni
  cuando están abiertos la cola o Ajustes.
- Letras: se leen del tag de la pista y se muestran en el panel **Lyrics**.
- Configuración: `%APPDATA%\takt\config.json` con escritura atómica (volumen, última pista/álbum,
  shuffle, tema activo y `library_dir` opcional).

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

## Fuentes remotas (estado)

- `internal/source` define el contrato base desacoplado (`Source`, `TrackRef`, `SearchQuery`,
  `StreamInfo`, `Capabilities`, `PlaylistProvider`) manteniendo el modo local offline como
  camino principal.
- La integración concreta de **YouTube Music** queda pendiente; **Spotify** está fuera de
  alcance por ahora.

## Ratón

- **Clic** en una fila de Albums, Songs o Queue: enfoca el panel y selecciona la fila.
- **Doble clic** en una fila: reproduce la canción seleccionada (o la primera del álbum).
- **Rueda** sobre Albums/Songs/Queue/Ajustes: desplaza la selección; sobre el transporte: ajusta el
  volumen (±5 %).
- **Clic** en `Anterior`, `Pausa`/`Reproducir` o `Siguiente`: controles centrados del transporte.
- **Clic** en `Cola`, `Aleatorio` o `Ajustes`: abre/cierra modales o alterna shuffle.
- **Clic o arrastre** en la barra de progreso: busca la posición correspondiente.
- **Clic** en la fila de búsqueda (`/`): activa la edición del filtro del panel.
- En **Ajustes**: clic en filas o en las mitades `[-/+]` del volumen ajusta el valor.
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
- `q`: abrir/cerrar la vista de cola.
- `o`: abrir/cerrar Ajustes.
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

### Vista de cola

- `↑` / `k`, `↓` / `j`, `PgUp` / `PgDn`, `Home` / `g`, `End` / `G`: navegar.
- `Enter`: reproducir la pista seleccionada sin alterar el orden de la cola.
- `q` / `Esc`: cerrar la cola.
- `s`: activar/desactivar shuffle.
- `Ctrl+C`: salir.

### Ajustes

- `o`: abrir Ajustes.
- `↑` / `k` y `↓` / `j`: mover selección.
- `←` / `h` y `→` / `l`: cambiar tema (vista previa inmediata) o volumen.
- `-` / `+`: ajustar volumen.
- `r`: recargar `addons/` en caliente.
- `Enter`: aplicar opción (editar ruta de biblioteca, recargar, guardar/aplicar o cerrar).
- `Esc`: cerrar y revertir vista previa de tema (en edición de biblioteca, cancelar edición).
- `Ctrl+C`: salir.
