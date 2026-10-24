$ErrorActionPreference = 'Stop'

$projectRoot = Split-Path -Parent $PSScriptRoot
$backendDirectory = Join-Path $projectRoot 'backend'
$webDirectory = Join-Path $projectRoot 'web'
$envFile = Join-Path $projectRoot '.env'

function Read-DotEnvValue {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Name
    )

    $escapedName = [regex]::Escape($Name)
    $line = Get-Content -LiteralPath $envFile | Where-Object {
        $_ -match "^\s*$escapedName\s*="
    } | Select-Object -First 1

    if (-not $line) {
        return ''
    }

    $value = ($line -split '=', 2)[1].Trim()
    if ($value.Length -ge 2 -and (($value.StartsWith('"') -and $value.EndsWith('"')) -or ($value.StartsWith("'") -and $value.EndsWith("'")))) {
        return $value.Substring(1, $value.Length - 2)
    }
    return $value
}

function Test-TcpPort {
    param(
        [Parameter(Mandatory = $true)]
        [int]$Port
    )

    $client = [System.Net.Sockets.TcpClient]::new()
    try {
        $connection = $client.ConnectAsync('127.0.0.1', $Port)
        return $connection.Wait(400) -and $client.Connected
    }
    catch {
        return $false
    }
    finally {
        $client.Dispose()
    }
}

if (-not (Test-Path -LiteralPath $envFile)) {
    throw "Missing $envFile. Copy .env.example to .env first."
}

$provider = Read-DotEnvValue -Name 'OFFERPILOT_TEXT_PROVIDER'
if ($provider -ne 'deepseek') {
    throw 'Set OFFERPILOT_TEXT_PROVIDER=deepseek in .env before starting.'
}

$deepSeekKey = Read-DotEnvValue -Name 'DEEPSEEK_API_KEY'
if ([string]::IsNullOrWhiteSpace($deepSeekKey) -or $deepSeekKey -eq 'sk-...') {
    throw 'DEEPSEEK_API_KEY is empty. Create a key at https://platform.deepseek.com/api_keys and add it to .env.'
}

foreach ($port in 3000, 3001) {
    if (Test-TcpPort -Port $port) {
        throw "Port $port is already in use. Stop the existing OfferPilot process and try again."
    }
}

$nodeCommand = Get-Command node -ErrorAction SilentlyContinue
$npmCommand = Get-Command npm.cmd -ErrorAction SilentlyContinue
if (-not $nodeCommand -or -not $npmCommand) {
    throw 'Node.js 24 and npm are required.'
}

$portableGo = Join-Path $env:LOCALAPPDATA 'OfferPilotTools\go1.26.5\go\bin\go.exe'
$goCommand = Get-Command go -ErrorAction SilentlyContinue
if (Test-Path -LiteralPath $portableGo) {
    $goExecutable = $portableGo
}
elseif ($goCommand) {
    $goExecutable = $goCommand.Source
}
else {
    throw 'Go 1.26.5 is required. Install Go or place the portable runtime under %LOCALAPPDATA%\OfferPilotTools\go1.26.5.'
}

if (-not (Test-Path -LiteralPath (Join-Path $webDirectory 'node_modules\next\package.json'))) {
    Write-Host 'Installing Web dependencies...'
    & $npmCommand.Source ci --prefix $webDirectory --registry=https://registry.npmmirror.com --replace-registry-host=always --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) {
        throw 'Web dependency installation failed.'
    }
}
$env:OFFERPILOT_API_KEY = Read-DotEnvValue -Name 'OFFERPILOT_API_KEY'
$env:GOPROXY = 'https://goproxy.cn,direct'
Write-Host 'Starting OfferPilot API with DeepSeek...'
$apiProcess = Start-Process -FilePath $goExecutable -ArgumentList @('run', './cmd/offerpilot-api') -WorkingDirectory $backendDirectory -PassThru

Write-Host 'Starting OfferPilot Web...'
$webProcess = Start-Process -FilePath $npmCommand.Source -ArgumentList @('run', 'dev') -WorkingDirectory $webDirectory -PassThru

$ready = $false
for ($attempt = 0; $attempt -lt 30; $attempt++) {
    Start-Sleep -Seconds 1
    try {
        $response = Invoke-WebRequest -UseBasicParsing -Uri 'http://127.0.0.1:3000/api/health' -TimeoutSec 2
        if ($response.StatusCode -eq 200) {
            $ready = $true
            break
        }
    }
    catch {
        if ($apiProcess.HasExited -or $webProcess.HasExited) {
            break
        }
    }
}

if (-not $ready) {
    throw 'OfferPilot did not become ready within 30 seconds. Check the API and Web windows for errors.'
}

Write-Host 'OfferPilot is ready: http://localhost:3000' -ForegroundColor Green
Start-Process 'http://localhost:3000'
