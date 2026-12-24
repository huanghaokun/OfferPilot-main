$ErrorActionPreference = "Stop"
$ProjectRoot = Split-Path -Parent $PSScriptRoot
Push-Location $ProjectRoot
try {
    python -m uvicorn continuous_rag.api:app --app-dir src --host 127.0.0.1 --port 8080 --reload
}
finally {
    Pop-Location
}

