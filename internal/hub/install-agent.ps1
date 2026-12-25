# Songololo agent installer for Windows, served by the Songololo hub at
#   <hub>/api/beszel/agent/install.ps1
# It downloads the agent from the same hub and installs it as a Windows service, so the
# computer needs no internet access, only HTTP(S) to the hub. Run it as administrator:
#
#   .\install-agent.ps1 -Key "<public key>" -Token "<token>" -Url "<hub url>" [-Port 45876]
#   .\install-agent.ps1 -Uninstall
#
# Options:
#   -Key KEY       hub public key (required)
#   -Token TOKEN   system or universal token
#   -Url URL       hub URL; the agent connects to it and downloads from it
#   -Port PORT     port the agent listens on as fallback (default 45876)
#   -Replace       stop and disable an existing beszel-agent service
#   -Uninstall     remove the Songololo agent
param(
    [string]$Key = '',
    [string]$Token = '',
    [string]$Url = '__HUB_URL__',
    [string]$Port = '45876',
    [switch]$Replace,
    [switch]$Uninstall
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads very slow
$temp = $null

try {
    $me = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'run this in a PowerShell window opened with "Run as administrator"'
    }
    if ([Environment]::OSVersion.Version.Major -lt 10) {
        throw 'the agent needs Windows 10, Windows Server 2016 or later'
    }
    if (-not [Environment]::Is64BitOperatingSystem) {
        throw 'the agent needs 64-bit Windows'
    }

    # also right in a 32-bit PowerShell
    $programs = $env:ProgramW6432
    if (-not $programs) { $programs = $env:ProgramFiles }
    $folder = Join-Path $programs 'Songololo Agent'

    if ($Uninstall) {
        $installed = Join-Path $folder 'songololo-agent.exe'
        if (-not (Test-Path -LiteralPath $installed)) { throw 'the Songololo agent is not installed here' }
        & $installed service uninstall
        if ($LASTEXITCODE -ne 0) { throw 'the agent could not be removed' }
        Remove-Item -LiteralPath $folder -Recurse -Force
        exit 0
    }

    if (-not $Key) { throw 'missing -Key <public key>' }
    if ($Url -notmatch '^https?://') { throw 'missing or invalid -Url <hub url>' }
    $Url = $Url.TrimEnd('/')
    if ($Url -like 'https:*') {
        # older versions of Windows PowerShell don't offer TLS 1.2 by themselves
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    }

    $temp = Join-Path ([IO.Path]::GetTempPath()) ('songololo-' + [guid]::NewGuid().ToString())
    New-Item -ItemType Directory -Path $temp | Out-Null
    $exe = Join-Path $temp 'songololo-agent.exe'
    $download = "$Url/api/beszel/agent/download/windows/amd64"
    Write-Host "Downloading the agent (windows/amd64) from $Url ..."
    try {
        Invoke-WebRequest -UseBasicParsing -Uri $download -OutFile $exe
        $sum = [string](Invoke-RestMethod -UseBasicParsing -Uri "$download.sha256")
    } catch {
        throw "download failed: $download`n  $($_.Exception.Message)`n  (404: the hub has no Windows agent; run install-hub.sh on the hub, see INSTALL.md)"
    }
    $want = $sum.Trim().Split(' ')[0]
    $have = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
    if ($want -ne $have) { throw 'checksum mismatch for the downloaded agent' }

    # the agent sets itself up: program folder, settings, service
    $options = @('service', 'install', '--key', $Key, '--url', $Url, '--listen', $Port)
    if ($Token) { $options += @('--token', $Token) }
    if ($Replace) { $options += '--replace' }
    & $exe $options
    if ($LASTEXITCODE -ne 0) { throw 'the agent was not installed' }
} catch {
    Write-Host "songololo: $($_.Exception.Message)" -ForegroundColor Red
    exit 1
} finally {
    if ($temp -and (Test-Path -LiteralPath $temp)) {
        Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
    }
}
