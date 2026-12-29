param(
    [Parameter(Mandatory = $true)]
    [string]$DestDir
)

# Tarea opcional del instalador: descarga yt-dlp.exe y ffmpeg.exe en
# {localappdata}\Takt\bin. Nunca hace fallar la instalación: Takt funciona sin
# estas herramientas en modo local offline.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch { }

New-Item -ItemType Directory -Path $DestDir -Force | Out-Null

function Copy-FromPath {
    param([string]$Name, [string]$Target)
    $cmd = Get-Command $Name -ErrorAction SilentlyContinue
    if (-not $cmd -or -not $cmd.Source) { return $false }
    try {
        $src = [IO.Path]::GetFullPath($cmd.Source)
        $dst = [IO.Path]::GetFullPath($Target)
        if ($src -ieq $dst) { return $true }
        Copy-Item -LiteralPath $src -Destination $Target -Force
        return $true
    } catch {
        return $false
    }
}

function Install-YtDlp {
    $target = Join-Path $DestDir 'yt-dlp.exe'
    if (Test-Path -LiteralPath $target) { return }
    $tmp = Join-Path $env:TEMP ('yt-dlp-' + [Guid]::NewGuid().ToString('N') + '.exe')
    try {
        Invoke-WebRequest -Uri 'https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp.exe' -OutFile $tmp -UseBasicParsing -TimeoutSec 120
        Move-Item -LiteralPath $tmp -Destination $target -Force
    } catch {
        Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
        [void](Copy-FromPath 'yt-dlp.exe' $target)
    }
}

function Install-FFmpeg {
    $target = Join-Path $DestDir 'ffmpeg.exe'
    if (Test-Path -LiteralPath $target) { return }
    $work = Join-Path $env:TEMP ('takt-ffmpeg-' + [Guid]::NewGuid().ToString('N'))
    $zip = Join-Path $work 'ffmpeg.zip'
    $out = Join-Path $work 'extract'
    try {
        New-Item -ItemType Directory -Path $work -Force | Out-Null
        Invoke-WebRequest -Uri 'https://www.gyan.dev/ffmpeg/builds/ffmpeg-release-essentials.zip' -OutFile $zip -UseBasicParsing -TimeoutSec 300
        Expand-Archive -LiteralPath $zip -DestinationPath $out -Force
        $exe = Get-ChildItem -LiteralPath $out -Filter 'ffmpeg.exe' -Recurse -File | Select-Object -First 1
        if ($exe) {
            Copy-Item -LiteralPath $exe.FullName -Destination $target -Force
        }
    } catch {
        [void](Copy-FromPath 'ffmpeg.exe' $target)
    } finally {
        Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
    }
}

Install-YtDlp
Install-FFmpeg
exit 0
