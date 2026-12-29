param(
    [ValidateSet('auto', 'x64', 'x32')]
    [string]$Architecture = 'auto',
    [string]$IsccPath = ''
)

# Compila dist\Takt-Setup-1.0.1.exe con Inno Setup (ISCC.exe).
# Descarga el binario del Release v1.0.1 correspondiente a la arquitectura,
# verifica su SHA-256 contra checksums.txt y usa dist\ como fallback local.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch { }

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$repoRoot = Split-Path -Parent $scriptDir
$issPath = Join-Path $scriptDir 'takt.iss'
$buildDir = Join-Path $scriptDir 'build'
$stageExe = Join-Path $buildDir 'takt.exe'
$distDir = Join-Path $repoRoot 'dist'
$localChecksums = Join-Path $distDir 'checksums.txt'
$releaseBase = 'https://github.com/jeral-dev/tatk/releases/download/v1.0.1/'

function Resolve-Iscc {
    param([string]$Requested)
    if ($Requested) {
        if (Test-Path -LiteralPath $Requested) {
            return (Resolve-Path -LiteralPath $Requested).Path
        }
        throw "ISCC.exe no encontrado en: $Requested"
    }
    $candidates = @()
    $pf86 = [Environment]::GetEnvironmentVariable('ProgramFiles(x86)')
    if ($pf86) { $candidates += (Join-Path $pf86 'Inno Setup 6\ISCC.exe') }
    if ($env:ProgramFiles) { $candidates += (Join-Path $env:ProgramFiles 'Inno Setup 6\ISCC.exe') }
    if ($env:LOCALAPPDATA) { $candidates += (Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe') }
    $cmd = Get-Command ISCC.exe -ErrorAction SilentlyContinue
    if ($cmd) { $candidates += $cmd.Source }
    foreach ($candidate in $candidates) {
        if ($candidate -and (Test-Path -LiteralPath $candidate)) {
            return (Resolve-Path -LiteralPath $candidate).Path
        }
    }
    throw 'ISCC.exe no encontrado. Instala Inno Setup 6 o pasa -IsccPath <ruta a ISCC.exe>.'
}

function Get-ExpectedHash {
    param([string]$ChecksumsPath, [string]$FileName)
    foreach ($line in Get-Content -LiteralPath $ChecksumsPath -Encoding UTF8) {
        if ($line -match '^\s*([0-9A-Fa-f]{64})\s+\*?(.+?)\s*$') {
            $name = [IO.Path]::GetFileName($Matches[2].Trim())
            if ($name -ieq $FileName) {
                return $Matches[1].ToLowerInvariant()
            }
        }
    }
    return $null
}

if ($Architecture -eq 'auto') {
    $Architecture = if ([Environment]::Is64BitOperatingSystem) { 'x64' } else { 'x32' }
}
$binaryName = if ($Architecture -eq 'x64') { 'takt_x64.exe' } else { 'takt_x32.exe' }
$localBinary = Join-Path $distDir $binaryName
$iscc = Resolve-Iscc $IsccPath

$work = Join-Path ([IO.Path]::GetTempPath()) ('takt-setup-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work -Force | Out-Null
try {
    $checksumsFile = Join-Path $work 'checksums.txt'
    $checksumsSource = $null
    try {
        Invoke-WebRequest -Uri ($releaseBase + 'checksums.txt') -OutFile $checksumsFile -UseBasicParsing -TimeoutSec 30
        $checksumsSource = $checksumsFile
    } catch {
        if (Test-Path -LiteralPath $localChecksums) {
            $checksumsSource = $localChecksums
        } else {
            throw "No se pudo descargar checksums.txt y no existe el fallback local $localChecksums"
        }
    }

    $expected = Get-ExpectedHash $checksumsSource $binaryName
    if (-not $expected) {
        throw "No se encontró el SHA-256 de $binaryName en $checksumsSource"
    }

    $download = Join-Path $work $binaryName
    $binarySource = $null
    try {
        Invoke-WebRequest -Uri ($releaseBase + $binaryName) -OutFile $download -UseBasicParsing -TimeoutSec 180
        $binarySource = $download
    } catch {
        if (Test-Path -LiteralPath $localBinary) {
            $binarySource = $localBinary
        } else {
            throw "No se pudo descargar $binaryName y no existe el fallback local $localBinary"
        }
    }

    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $binarySource).Hash.ToLowerInvariant()
    if ($actual -ne $expected) {
        throw "SHA-256 no coincide para $binaryName (esperado $expected, obtenido $actual)"
    }

    New-Item -ItemType Directory -Path $buildDir -Force | Out-Null
    Copy-Item -LiteralPath $binarySource -Destination $stageExe -Force
    New-Item -ItemType Directory -Path $distDir -Force | Out-Null

    & $iscc $issPath
    if ($LASTEXITCODE -ne 0) {
        throw "ISCC.exe terminó con código $LASTEXITCODE"
    }

    $setupPath = Join-Path $distDir 'Takt-Setup-1.0.1.exe'
    if (-not (Test-Path -LiteralPath $setupPath)) {
        throw "ISCC.exe no generó $setupPath"
    }
    Write-Host "Instalador generado: $setupPath ($Architecture, SHA-256 $actual)"
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $buildDir -Recurse -Force -ErrorAction SilentlyContinue
}
