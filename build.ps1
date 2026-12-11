<#
  Build the widget, deploy it to the folder the desktop shortcut runs from,
  and restart it.

  The desktop shortcut "AGY Quota Widget.lnk" points at
  %LOCALAPPDATA%\AgyWidget\AgyWidget.exe, so a build in the repo is not visible
  to the user until it is copied there.

  Usage:
    powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1
    powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -NoRestart
    powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1 -SkipTests
#>
param(
  [switch]$NoRestart,
  [switch]$SkipTests
)

$ErrorActionPreference = 'Stop'

$repo       = Split-Path -Parent $MyInvocation.MyCommand.Path
$installDir = Join-Path $env:LOCALAPPDATA 'AgyWidget'
$exeName    = 'AgyWidget.exe'
$procName   = [IO.Path]::GetFileNameWithoutExtension($exeName)

function Stop-Widget {
  $procs = Get-Process -Name $procName -ErrorAction SilentlyContinue
  if (-not $procs) { return }
  foreach ($p in $procs) {
    # Close gracefully first: a hard kill can leave WebView2's user data folder
    # locked, and the next start then fails with ERROR_BUSY.
    if ($p.CloseMainWindow()) { [void]$p.WaitForExit(3000) }
    if (-not $p.HasExited) { $p.Kill(); [void]$p.WaitForExit(3000) }
  }
  Start-Sleep -Milliseconds 500
}

Push-Location $repo
try {
  if (-not $SkipTests) {
    Write-Host '==> go vet'
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet failed' }

    Write-Host '==> go test'
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw 'go test failed' }
  }

  Write-Host '==> stop running widget'
  Stop-Widget

  Write-Host '==> build'
  go build -ldflags='-H=windowsgui -s -w' -o $exeName .
  if ($LASTEXITCODE -ne 0) { throw 'build failed' }

  Write-Host "==> deploy to $installDir"
  New-Item -ItemType Directory -Force -Path $installDir | Out-Null
  Copy-Item (Join-Path $repo $exeName) (Join-Path $installDir $exeName) -Force
  if (Test-Path (Join-Path $repo 'agy-widget.ico')) {
    Copy-Item (Join-Path $repo 'agy-widget.ico') (Join-Path $installDir 'agy-widget.ico') -Force
  }

  $deployed = Join-Path $installDir $exeName
  $item     = Get-Item $deployed
  $sha      = (Get-FileHash $deployed -Algorithm SHA256).Hash
  Write-Host ("    {0}" -f $deployed)
  Write-Host ("    {0} bytes  sha256={1}  built={2:HH:mm:ss}" -f $item.Length, $sha.Substring(0, 12), $item.LastWriteTime)

  if (-not $NoRestart) {
    Write-Host '==> start'
    Start-Process -FilePath $deployed -WorkingDirectory $installDir
    Start-Sleep -Seconds 2
    $p = Get-Process -Name $procName -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($p) {
      Write-Host ("    running pid={0} started={1:HH:mm:ss}" -f $p.Id, $p.StartTime)
    } else {
      Write-Warning '    widget did not stay running — check the WebView2 error above'
    }
  }
}
finally {
  Pop-Location
}
