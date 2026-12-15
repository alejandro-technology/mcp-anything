param(
    [string]$Version = $env:VERSION
)

$ErrorActionPreference = "Stop"

$Repo = "alejandro-technology/mcp-anything"
$BinaryName = "mcp-anything.exe"
$InstallDir = if ($env:INSTALL_DIR) { $env:INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "Programs\mcp-anything" }

function Show-ManualPathInstructions {
    param([string]$Dir)
    Write-Host ""
    Write-Host "No se pudo añadir '$Dir' a la variable de entorno PATH automáticamente." -ForegroundColor Yellow
    Write-Host "Añádelo manualmente ejecutando en PowerShell:"
    Write-Host "  `$p = [Environment]::GetEnvironmentVariable('Path', 'User'); [Environment]::SetEnvironmentVariable('Path', `"`$p;$Dir`", 'User')"
    Write-Host "O desde Windows: Editar las variables de entorno del sistema -> Variables de usuario -> Path -> Nuevo -> $Dir"
    Write-Host "Después abre una nueva terminal."
}

function Ensure-InPath {
    param([string]$Dir)

    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $entries = if ($userPath) { $userPath -split ";" | Where-Object { $_ -ne "" } } else { @() }

    if ($entries -contains $Dir) {
        if (($env:Path -split ";") -notcontains $Dir) {
            $env:Path = "$env:Path;$Dir"
        }
        return
    }

    try {
        $newPath = if ([string]::IsNullOrWhiteSpace($userPath)) { $Dir } else { "$($userPath.TrimEnd(';'));$Dir" }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        $env:Path = "$env:Path;$Dir"
        Write-Host "Se añadió '$Dir' a la variable de entorno PATH (Usuario)." -ForegroundColor Green
        Write-Host "Si ya tenías otras terminales abiertas, ábrelas de nuevo para usar 'mcp-anything'."
    }
    catch {
        Show-ManualPathInstructions -Dir $Dir
    }
}

$arch = if ([Environment]::Is64BitOperatingSystem) { "amd64" } else { throw "Solo se soporta Windows x64 (amd64)." }

if ([string]::IsNullOrWhiteSpace($Version)) {
    $release = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers @{ "User-Agent" = "mcp-anything-installer" }
    $tag = $release.tag_name
} else {
    $tag = if ($Version.StartsWith("v")) { $Version } else { "v$Version" }
}

if ([string]::IsNullOrWhiteSpace($tag)) {
    throw "No se pudo determinar la versión a instalar."
}

$versionNum = $tag.TrimStart("v")
$archive = "mcp-anything_${versionNum}_windows_${arch}.zip"
$baseUrl = "https://github.com/repos/$Repo/releases/download/$tag"

$tmpDir = Join-Path $env:TEMP ("mcp-anything-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir | Out-Null

try {
    $archivePath = Join-Path $tmpDir $archive
    $checksumsPath = Join-Path $tmpDir "checksums.txt"

    Write-Host "Descargando mcp-anything $tag (windows/$arch)..."
    Invoke-WebRequest -Uri "$baseUrl/$archive" -OutFile $archivePath -UseBasicParsing
    Invoke-WebRequest -Uri "$baseUrl/checksums.txt" -OutFile $checksumsPath -UseBasicParsing

    $checksumLine = Get-Content $checksumsPath | Where-Object { $_ -match "\s+\*?$([regex]::Escape($archive))$" } | Select-Object -First 1
    if (-not $checksumLine) {
        throw "No se encontró checksum para $archive en checksums.txt"
    }
    $expectedHash = ($checksumLine -split "\s+")[0].ToLowerInvariant()
    $actualHash = (Get-FileHash -Path $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()

    if ($expectedHash -ne $actualHash) {
        throw "Checksum inválido para $archive (esperado: $expectedHash, obtenido: $actualHash)"
    }

    $extractDir = Join-Path $tmpDir "extract"
    Expand-Archive -Path $archivePath -DestinationPath $extractDir -Force

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $destBin = Join-Path $InstallDir $BinaryName
    Copy-Item -Path (Join-Path $extractDir $BinaryName) -Destination $destBin -Force

    Write-Host "Instalado en $destBin" -ForegroundColor Green
    & $destBin version

    Ensure-InPath -Dir $InstallDir
}
finally {
    if (Test-Path $tmpDir) {
        Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
