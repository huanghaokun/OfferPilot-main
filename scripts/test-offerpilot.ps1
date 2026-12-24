[CmdletBinding()]
param(
    [switch]$Quick,
    [switch]$SkipInstall
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$projectRoot = Split-Path -Parent $PSScriptRoot
$backendDirectory = Join-Path $projectRoot 'backend'
$webDirectory = Join-Path $projectRoot 'web'
$ragDirectory = Join-Path $projectRoot 'rag-service'
$runLogDirectory = Join-Path $projectRoot '.runlogs\tests'
$startedAt = Get-Date

function Resolve-Executable {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Name,

        [string]$Fallback = ''
    )

    if ($Fallback -and (Test-Path -LiteralPath $Fallback)) {
        return $Fallback
    }

    $command = Get-Command $Name -ErrorAction SilentlyContinue
    if (-not $command) {
        throw "Required executable '$Name' was not found on PATH."
    }
    return $command.Source
}

function Invoke-TestStep {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Name,

        [Parameter(Mandatory = $true)]
        [string]$Executable,

        [Parameter(Mandatory = $true)]
        [string[]]$Arguments,

        [Parameter(Mandatory = $true)]
        [string]$WorkingDirectory
    )

    Write-Host ''
    Write-Host "==> $Name" -ForegroundColor Cyan
    Write-Host "    $Executable $($Arguments -join ' ')"

    Push-Location -LiteralPath $WorkingDirectory
    try {
        & $Executable @Arguments
        if ($LASTEXITCODE -ne 0) {
            throw "$Name failed with exit code $LASTEXITCODE."
        }
    }
    finally {
        Pop-Location
    }

    Write-Host "PASS: $Name" -ForegroundColor Green
}

function Assert-ToolVersions {
    param(
        [Parameter(Mandatory = $true)]
        [string]$NodeExecutable,

        [Parameter(Mandatory = $true)]
        [string]$GoExecutable
    )

    $nodeVersion = (& $NodeExecutable --version).Trim()
    if ($LASTEXITCODE -ne 0 -or $nodeVersion -notmatch '^v24\.') {
        throw "Node.js 24 is required, but '$nodeVersion' is active."
    }

    $goVersion = (& $GoExecutable version).Trim()
    if ($LASTEXITCODE -ne 0 -or $goVersion -notmatch '\bgo1\.26(\.|\s)') {
        throw "Go 1.26 is required, but '$goVersion' is active."
    }

    Write-Host "Node: $nodeVersion"
    Write-Host "Go:   $goVersion"
}

function Install-DependenciesIfMissing {
    param(
        [Parameter(Mandatory = $true)]
        [string]$NpmExecutable
    )

    $rootVitest = Join-Path $projectRoot 'node_modules\vitest\package.json'
    if (-not (Test-Path -LiteralPath $rootVitest)) {
        if ($SkipInstall) {
            throw 'Root dependencies are missing and -SkipInstall was specified.'
        }
        Invoke-TestStep -Name 'Install root dependencies' `
            -Executable $NpmExecutable `
            -Arguments @('ci', '--no-audit', '--no-fund') `
            -WorkingDirectory $projectRoot
    }

    $webNext = Join-Path $webDirectory 'node_modules\next\package.json'
    if (-not (Test-Path -LiteralPath $webNext)) {
        if ($SkipInstall) {
            throw 'Web dependencies are missing and -SkipInstall was specified.'
        }
        Invoke-TestStep -Name 'Install Web dependencies' `
            -Executable $NpmExecutable `
            -Arguments @('ci', '--no-audit', '--no-fund') `
            -WorkingDirectory $webDirectory
    }
}

New-Item -ItemType Directory -Force -Path $runLogDirectory | Out-Null
$logPath = Join-Path $runLogDirectory ("offerpilot-test-{0}.log" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))
$transcriptStarted = $false

try {
    try {
        Start-Transcript -LiteralPath $logPath -Force | Out-Null
        $transcriptStarted = $true
    }
    catch {
        Write-Warning "Could not start a transcript log: $($_.Exception.Message)"
    }

    Write-Host 'OfferPilot verification' -ForegroundColor White
    Write-Host "Project: $projectRoot"
    Write-Host "Mode:    $(if ($Quick) { 'quick' } else { 'full' })"

    $nodeExecutable = Resolve-Executable -Name 'node'
    $npmExecutable = Resolve-Executable -Name 'npm.cmd'
    $portableGo = Join-Path $env:LOCALAPPDATA 'OfferPilotTools\go1.26.5\go\bin\go.exe'
    $goExecutable = Resolve-Executable -Name 'go' -Fallback $portableGo
	$pythonExecutable = Resolve-Executable -Name 'python'

    Assert-ToolVersions -NodeExecutable $nodeExecutable -GoExecutable $goExecutable
    Install-DependenciesIfMissing -NpmExecutable $npmExecutable

	& $pythonExecutable -c 'import pytest, fastapi, httpx, pydantic, bs4' 2>$null
	if ($LASTEXITCODE -ne 0) {
		if ($SkipInstall) {
			throw 'Continuous RAG test dependencies are missing and -SkipInstall was specified.'
		}
		Invoke-TestStep -Name 'Install Continuous RAG test dependencies' `
			-Executable $pythonExecutable `
			-Arguments @('-m', 'pip', 'install', '-e', '.[dev]') `
			-WorkingDirectory $ragDirectory
	}

	Invoke-TestStep -Name 'Continuous RAG tests' `
		-Executable $pythonExecutable `
		-Arguments @('-m', 'pytest') `
		-WorkingDirectory $ragDirectory

    $assessmentDirectory = Join-Path $backendDirectory 'internal\assessment'
    if (Test-Path -LiteralPath $assessmentDirectory) {
        Invoke-TestStep -Name 'Assessment focused Go tests' `
            -Executable $goExecutable `
            -Arguments @('test', './internal/assessment', './internal/knowledge', './internal/httpapi', '-count=1') `
            -WorkingDirectory $backendDirectory
    }
    else {
        Write-Host ''
        Write-Host 'SKIP: internal/assessment does not exist yet.' -ForegroundColor Yellow
    }

    if (-not $Quick) {
        Invoke-TestStep -Name 'Root TypeScript unit and E2E tests' `
            -Executable $npmExecutable `
            -Arguments @('test', '--', '--run') `
            -WorkingDirectory $projectRoot

        Invoke-TestStep -Name 'All Go tests' `
            -Executable $goExecutable `
            -Arguments @('test', './...', '-count=1') `
            -WorkingDirectory $backendDirectory

        Invoke-TestStep -Name 'Deterministic offline eval gate' `
            -Executable $goExecutable `
            -Arguments @('run', './cmd/offerpilot-eval', '-pretty=false') `
            -WorkingDirectory $backendDirectory

        $assessmentEvalDirectory = Join-Path $backendDirectory 'cmd\offerpilot-assessment-eval'
        if (Test-Path -LiteralPath $assessmentEvalDirectory) {
            Invoke-TestStep -Name 'Assessment offline eval gate' `
                -Executable $goExecutable `
                -Arguments @('run', './cmd/offerpilot-assessment-eval', '-pretty=false') `
                -WorkingDirectory $backendDirectory
        }

        Invoke-TestStep -Name 'Go vet' `
            -Executable $goExecutable `
            -Arguments @('vet', './...') `
            -WorkingDirectory $backendDirectory
    }

    Invoke-TestStep -Name 'Next.js production build' `
        -Executable $npmExecutable `
        -Arguments @('run', 'build') `
        -WorkingDirectory $webDirectory

    $elapsed = (Get-Date) - $startedAt
    Write-Host ''
    Write-Host 'ALL CHECKS PASSED' -ForegroundColor Green
    Write-Host ("Elapsed: {0:mm\:ss}" -f $elapsed)
    if ($transcriptStarted) {
        Write-Host "Log:     $logPath"
    }
}
catch {
    $elapsed = (Get-Date) - $startedAt
    Write-Host ''
    Write-Host 'VERIFICATION FAILED' -ForegroundColor Red
    Write-Host $_.Exception.Message -ForegroundColor Red
    Write-Host ("Elapsed: {0:mm\:ss}" -f $elapsed)
    if ($transcriptStarted) {
        Write-Host "Log:     $logPath"
    }
    exit 1
}
finally {
    if ($transcriptStarted) {
        Stop-Transcript | Out-Null
    }
}

