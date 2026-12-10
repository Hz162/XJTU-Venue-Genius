param(
    [string]$ReleaseDir = (Join-Path $PSScriptRoot '..\frontend\build\windows\x64\runner\Release'),
    [string]$RedistRoot = ''
)

$ErrorActionPreference = 'Stop'
if (-not (Test-Path -LiteralPath $ReleaseDir -PathType Container)) {
    throw 'Build the Windows release before staging its runtime.'
}
if (-not $RedistRoot) {
    $vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
    if (-not (Test-Path -LiteralPath $vswhere)) { throw 'Visual Studio locator not found; provide -RedistRoot.' }
    $vsInstall = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
    if (-not $vsInstall) { throw 'Visual Studio C++ build tools were not found.' }
    $versions = Get-ChildItem -LiteralPath (Join-Path $vsInstall 'VC\Redist\MSVC') -Directory |
        Where-Object { $_.Name -match '^\d+\.\d+\.\d+$' } |
        Sort-Object { [version]$_.Name } -Descending
    foreach ($versionDir in $versions) {
        $crt = Get-ChildItem -LiteralPath (Join-Path $versionDir.FullName 'x64') -Directory -Filter 'Microsoft.VC*.CRT' -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($crt) { $RedistRoot = $crt.FullName; break }
    }
}
if (-not $RedistRoot) { throw 'The x64 redistributable runtime was not found.' }
foreach ($dllName in @('msvcp140.dll', 'vcruntime140.dll', 'vcruntime140_1.dll')) {
    $source = Join-Path $RedistRoot $dllName
    if (-not (Test-Path -LiteralPath $source -PathType Leaf)) { throw "Missing redistributable: $source" }
    Copy-Item -LiteralPath $source -Destination (Join-Path $ReleaseDir $dllName) -Force
}
Write-Output "Staged x64 C++ runtime from $RedistRoot"
