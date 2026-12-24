$ErrorActionPreference = 'Stop'

$projectRoot = Split-Path -Parent $PSScriptRoot
$backendDirectory = Join-Path $projectRoot 'backend'
$webDirectory = Join-Path $projectRoot 'web'
$ragDirectory = Join-Path $projectRoot 'rag-service'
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

$ragAlreadyRunning = $false
if (Test-TcpPort -Port 8080) {
    try {
        $ragHealth = Invoke-RestMethod -Uri 'http://127.0.0.1:8080/health/ready' -TimeoutSec 2
        $ragAlreadyRunning = $ragHealth.status -eq 'ready'
    }
    catch {
        throw 'Port 8080 is occupied by a service that is not OfferPilot Continuous RAG.'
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

$ragPython = Join-Path $ragDirectory '.venv\Scripts\python.exe'
if (-not (Test-Path -LiteralPath $ragPython)) {
    $pythonCommand = Get-Command python -ErrorAction SilentlyContinue
    if (-not $pythonCommand) {
        throw 'Python 3.11 or later is required for the Continuous RAG service.'
    }
    $ragPython = $pythonCommand.Source
}
if (-not $ragAlreadyRunning) {
    & $ragPython -c 'import fastapi, uvicorn, bs4, httpx, pydantic' 2>$null
    if ($LASTEXITCODE -ne 0) {
        Write-Host 'Installing Continuous RAG dependencies...'
        & $ragPython -m pip install -e $ragDirectory
        if ($LASTEXITCODE -ne 0) {
            throw 'Continuous RAG dependency installation failed.'
        }
    }
}

foreach ($ragSetting in @(
    'RAG_DATABASE_PATH', 'RAG_EMBEDDING_PROVIDER', 'RAG_EMBEDDING_BASE_URL',
    'RAG_EMBEDDING_API_KEY', 'RAG_EMBEDDING_MODEL', 'RAG_EMBEDDING_DEVICE',
    'RAG_EMBEDDING_BATCH_SIZE', 'RAG_EMBEDDING_QUERY_PREFIX', 'RAG_LLM_BASE_URL',
    'RAG_LLM_API_KEY', 'RAG_LLM_MODEL'
)) {
    $ragValue = Read-DotEnvValue -Name $ragSetting
    if (-not [string]::IsNullOrWhiteSpace($ragValue)) {
        [Environment]::SetEnvironmentVariable($ragSetting, $ragValue, 'Process')
    }
}
$configuredRagUrl = Read-DotEnvValue -Name 'OFFERPILOT_RAG_URL'
if ([string]::IsNullOrWhiteSpace($configuredRagUrl)) {
    $configuredRagUrl = 'http://127.0.0.1:8080'
}
$env:OFFERPILOT_RAG_URL = $configuredRagUrl
$env:RAG_SERVICE_URL = $configuredRagUrl
$env:OFFERPILOT_API_KEY = Read-DotEnvValue -Name 'OFFERPILOT_API_KEY'
$env:GOPROXY = 'https://goproxy.cn,direct'

if (-not $ragAlreadyRunning) {
    Write-Host 'Starting Continuous RAG...'
    $ragProcess = Start-Process -FilePath $ragPython -ArgumentList @(
        '-m', 'uvicorn', 'continuous_rag.api:app', '--app-dir', 'src',
        '--host', '127.0.0.1', '--port', '8080'
    ) -WorkingDirectory $ragDirectory -WindowStyle Hidden -PassThru
    $ragReady = $false
    for ($attempt = 0; $attempt -lt 20; $attempt++) {
        Start-Sleep -Milliseconds 500
        try {
            $ragHealth = Invoke-RestMethod -Uri 'http://127.0.0.1:8080/health/ready' -TimeoutSec 2
            if ($ragHealth.status -eq 'ready') {
                $ragReady = $true
                break
            }
        }
        catch {
            if ($ragProcess.HasExited) { break }
        }
    }
    if (-not $ragReady) {
        throw 'Continuous RAG did not become ready. Run rag-service/scripts/start.ps1 to inspect the error.'
    }
}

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
