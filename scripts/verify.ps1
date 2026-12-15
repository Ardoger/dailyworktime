# Suite that the orchestrator (and the dev, with exactly this script) runs on each commit.
# Angular first (the Go binary embeds its build), then Go. Exit code 0 = passed.
# Do not edit from a chain: the orchestrator's write guards protect this file.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

function Step([string]$name, [scriptblock]$body) {
    Write-Host "== $name"
    & $body
    if ($LASTEXITCODE -ne 0) { Write-Host "FAILED: $name (exit $LASTEXITCODE)"; exit 1 }
}

# Local test database for the store/integration tests (skipped without it).
# Container dwt-test-postgres on 127.0.0.1:5441, trust auth, local only.
if (-not $env:TEST_DATABASE_URL) {
    $probe = Test-NetConnection -ComputerName 127.0.0.1 -Port 5441 -InformationLevel Quiet -WarningAction SilentlyContinue
    if ($probe) { $env:TEST_DATABASE_URL = 'postgres://dwt@127.0.0.1:5441/dwt_test?sslmode=disable' }
}
if ($env:TEST_DATABASE_URL) { Write-Host '== TEST_DATABASE_URL set: integration tests run' } else { Write-Host '== TEST_DATABASE_URL not set: integration tests skip' }

# Angular 22 needs Node >= 24.15. Agent CLIs may run under an older pinned Node (Volta):
# put the newest installed Volta Node image first on PATH when the current one is too old.
function NodeOk { try { $v = [version]((node -v).TrimStart('v')); return $v -ge [version]'24.15.0' } catch { return $false } }
if (-not (NodeOk)) {
    $images = Join-Path $env:LOCALAPPDATA 'Volta\tools\image\node'
    $best = Get-ChildItem $images -Directory -ErrorAction SilentlyContinue |
        Where-Object { $_.Name -match '^\d+\.\d+\.\d+$' -and [version]$_.Name -ge [version]'24.15.0' } |
        Sort-Object { [version]$_.Name } -Descending | Select-Object -First 1
    if ($best) { $env:PATH = $best.FullName + ';' + $env:PATH; Write-Host "== using Node $($best.Name) from Volta" }
}
Write-Host "== node $(node -v)"

# Karma (ChromeHeadless) and chromedp need a Chromium browser: fall back to Edge on Windows.
$edge = 'C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe'
if (-not $env:CHROME_BIN -and (Test-Path $edge)) { $env:CHROME_BIN = $edge }
if (-not $env:CHROMIUM_PATH -and $env:CHROME_BIN) { $env:CHROMIUM_PATH = $env:CHROME_BIN }

# OCR (internal/ocr): Tesseract from its Windows install folder when it is not on PATH, and
# the language data (eng, spa) from the user's tessdata folder when Program Files lacks spa.
if (-not (Get-Command tesseract -ErrorAction SilentlyContinue)) {
    $tessDir = 'C:\Program Files\Tesseract-OCR'
    if (Test-Path (Join-Path $tessDir 'tesseract.exe')) { $env:PATH = $tessDir + ';' + $env:PATH }
}
if (-not $env:TESSDATA_PREFIX) {
    $userTess = Join-Path $env:USERPROFILE 'tessdata'
    if (Test-Path (Join-Path $userTess 'spa.traineddata')) { $env:TESSDATA_PREFIX = $userTess }
}
if (Get-Command tesseract -ErrorAction SilentlyContinue) { Write-Host '== tesseract found: OCR tests run' } else { Write-Host '== tesseract not found: OCR tests skip' }

if (Test-Path web/package.json) {
    Push-Location web
    try {
        # The dev cannot run npm by hand: install whenever package.json or the lockfile
        # differ from what node_modules was installed from. A missing lockfile is created
        # here and must be committed.
        $hashFile = 'node_modules/.verify-deps-hash'
        function DepsHash { $h = (Get-FileHash package.json -Algorithm SHA256).Hash; if (Test-Path package-lock.json) { $h += (Get-FileHash package-lock.json -Algorithm SHA256).Hash }; $h }
        $installed = if (Test-Path $hashFile) { (Get-Content $hashFile -Raw).Trim() } else { '' }
        if ($installed -ne (DepsHash)) {
            if (Test-Path package-lock.json) {
                Write-Host '== npm ci'
                npm ci --no-audit --no-fund
                if ($LASTEXITCODE -ne 0) {
                    # package.json changed (new or updated dependency) and the lockfile no longer matches.
                    Step 'npm install (updates package-lock.json: commit it)' { npm install --no-audit --no-fund }
                }
            }
            else { Step 'npm install (creates package-lock.json: commit it)' { npm install --no-audit --no-fund } }
            Set-Content $hashFile (DepsHash)
        }
        $pkg = Get-Content package.json -Raw | ConvertFrom-Json
        Step 'ng build' { npm run build }
        if ($pkg.scripts.test) { Step 'ng test' { npm test -- --watch=false --browsers=ChromeHeadless } }
    } finally { Pop-Location }
}

if (Test-Path go.mod) {
    function ModHash { $h = (Get-FileHash go.mod -Algorithm SHA256).Hash; if (Test-Path go.sum) { $h += (Get-FileHash go.sum -Algorithm SHA256).Hash }; $h }
    $before = ModHash
    Step 'go mod tidy' { go mod tidy }
    if ((ModHash) -ne $before) {
        Write-Host 'FAILED: go.mod/go.sum were not tidy. go mod tidy has updated them in the working tree: git add go.mod go.sum, commit and run the suite again.'
        exit 1
    }
    Step 'go build' { go build ./... }
    Step 'go vet'   { go vet ./... }
    Step 'go test'  { go test ./... -count=1 }
}

# Build output must be ignored by git: list what would still be committed.
$left = git status --porcelain --untracked-files=all
if ($left) {
    Write-Host 'WARNING: files not committed (commit what belongs to the repo; build output goes in .gitignore):'
    Write-Host ($left -join "`n")
}
Write-Host 'verify: OK'
