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
#   -NoFastfetch   don't install fastfetch (System information) from the hub
#   -NoSpeedtest   don't install the Ookla speedtest CLI from the hub
#   -NoFirewall    don't add rules to the Windows firewall (performance tests, traceroutes)
#   -Uninstall     remove the Songololo agent
param(
    [string]$Key = '',
    [string]$Token = '',
    [string]$Url = '__HUB_URL__',
    [string]$Port = '45876',
    [switch]$Replace,
    [switch]$NoFastfetch,
    [switch]$NoSpeedtest,
    [switch]$NoFirewall,
    [switch]$Uninstall
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads very slow
$temp = $null

# downloads a program from the hub and checks it
function Get-FromHub([string]$From, [string]$To) {
    Invoke-WebRequest -UseBasicParsing -Uri $From -OutFile $To
    $sum = [string](Invoke-RestMethod -UseBasicParsing -Uri "$From.sha256")
    $want = $sum.Trim().Split(' ')[0]
    $have = (Get-FileHash -LiteralPath $To -Algorithm SHA256).Hash
    if ($want -ne $have) { throw "checksum mismatch for $From" }
}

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
        Get-FromHub $download $exe
    } catch {
        throw "download failed: $download`n  $($_.Exception.Message)`n  (404: the hub has no Windows agent; run install-hub.sh on the hub, see INSTALL.md)"
    }
    # what the agent can do without: fastfetch for System information, speedtest for speed tests,
    # trip (trippy) for traceroutes, iperf3 (with the library it needs) for performance tests
    $tools = @('trip', 'iperf3', 'cygwin1.dll')
    if (-not $NoFastfetch) { $tools += 'fastfetch' }
    if (-not $NoSpeedtest) { $tools += 'speedtest' }
    foreach ($name in $tools) {
        $file = $name
        if ($name -notlike '*.dll') { $file = "$name.exe" }
        $tool = Join-Path $temp $file
        try {
            Get-FromHub "$download/$name" $tool
            Write-Host "Downloaded $name from the hub"
        } catch {
            Remove-Item -LiteralPath $tool -Force -ErrorAction SilentlyContinue
            Write-Host "Without $name, the hub doesn't have it: $($_.Exception.Message)"
        }
    }

    # the agent sets itself up: program folder with what was downloaded, settings, service
    $options = @('service', 'install', '--key', $Key, '--url', $Url, '--listen', $Port)
    if ($Token) { $options += @('--token', $Token) }
    if ($Replace) { $options += '--replace' }
    if ($NoFirewall) { $options += '--no-firewall' }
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
