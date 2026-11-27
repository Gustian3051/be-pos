param(
    [string]$BaseUrl = "",
    [string]$Username = $env:QA_USERNAME,
    [string]$Password = $env:QA_PASSWORD,
    [string]$DatabaseUrl = $env:QA_DATABASE_URL,
    [switch]$SkipMigrate,
    [switch]$UseRunningApi,
    [switch]$KeepApiRunning,
    [switch]$KeepShiftOpen,
    [switch]$SkipDirectDatabaseCheck,
    [switch]$AllowRemote
)

$ErrorActionPreference = "Stop"
$ProjectRoot = Split-Path -Parent $PSScriptRoot
Set-Location $ProjectRoot

if ([string]::IsNullOrWhiteSpace($Username)) {
    throw "Isi -Username (atau QA_USERNAME) dengan akun pemilik toko uji."
}

# Pengaman: migrasi dan data uji tidak boleh mengenai database nyata.
function Get-QaSetting([string]$Name) {
    $value = [Environment]::GetEnvironmentVariable($Name)
    if ([string]::IsNullOrWhiteSpace($value) -and (Test-Path ".env")) {
        $line = Get-Content ".env" | Where-Object { $_ -match "^\s*$Name\s*=" } | Select-Object -Last 1
        if ($line) { $value = ($line -split "=", 2)[1].Trim().Trim('"').Trim("'") }
    }
    return $value
}
if ((Get-QaSetting "APP_ENV") -eq "production") {
    throw "Ditolak: APP_ENV=production."
}
$targetDatabase = if ($DatabaseUrl) { $DatabaseUrl } else { Get-QaSetting "DATABASE_URL" }
$targets = @($targetDatabase, $BaseUrl) | Where-Object { $_ }
foreach ($target in $targets) {
    $targetHost = ([Uri]$target).Host
    if (@("localhost", "127.0.0.1", "::1", "[::1]") -notcontains $targetHost -and -not $AllowRemote) {
        throw "Ditolak: $targetHost bukan mesin lokal. Pakai -AllowRemote hanya untuk server uji."
    }
}
if (-not $targetDatabase) { throw "DATABASE_URL tidak ditemukan." }
if ($AllowRemote) { $env:QA_ALLOW_REMOTE = "yes" }

if ([string]::IsNullOrWhiteSpace($Password)) {
    $SecurePassword = Read-Host "Masukkan kata sandi akun $Username" -AsSecureString
    $Password = [System.Net.NetworkCredential]::new("", $SecurePassword).Password
}

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "Go tidak ditemukan. Pasang Go 1.25.9 atau versi yang sesuai dengan go.mod."
}
if (-not (Get-Command node -ErrorAction SilentlyContinue)) {
    throw "Node.js tidak ditemukan. Node.js diperlukan untuk menjalankan skenario QA otomatis."
}

function Get-FreeTcpPort {
    $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
    try {
        $listener.Start()
        return ([System.Net.IPEndPoint]$listener.LocalEndpoint).Port
    }
    finally {
        $listener.Stop()
    }
}

if ([string]::IsNullOrWhiteSpace($BaseUrl)) {
    if ($UseRunningApi) {
        $BaseUrl = "http://localhost:8080/api/v1"
    }
    else {
        $BaseUrl = "http://127.0.0.1:$(Get-FreeTcpPort)/api/v1"
    }
}
$BaseUrl = $BaseUrl.TrimEnd('/')
$origin = ([Uri]$BaseUrl).GetLeftPart([System.UriPartial]::Authority)
$healthUrl = "$origin/health/ready"
$apiPort = ([Uri]$BaseUrl).Port

$startedApi = $false
$apiProcess = $null
$stdout = $null
$stderr = $null
$originalDatabaseUrl = $env:DATABASE_URL
$originalHttpAddr = $env:HTTP_ADDR
$originalBaseUrl = $env:QA_BASE_URL
$originalUsername = $env:QA_USERNAME
$originalPassword = $env:QA_PASSWORD
$originalRunId = $env:QA_RUN_ID
$originalReportDir = $env:QA_REPORT_DIR
$originalCloseShift = $env:QA_CLOSE_SHIFT
if (-not [string]::IsNullOrWhiteSpace($DatabaseUrl)) {
    $env:DATABASE_URL = $DatabaseUrl
}

$runId = "QA-CAFE-$((Get-Date).ToUniversalTime().ToString('yyyyMMddHHmmss'))-$([guid]::NewGuid().ToString('N').Substring(0, 6).ToUpperInvariant())"
$reportDirectory = Join-Path $ProjectRoot "qa-reports"
$reportPath = Join-Path $reportDirectory "$runId.json"
New-Item -ItemType Directory -Force -Path $reportDirectory | Out-Null
$stdout = Join-Path $reportDirectory "$runId-api.stdout.log"
$stderr = Join-Path $reportDirectory "$runId-api.stderr.log"

function Test-ApiReady {
    try {
        $response = Invoke-RestMethod -Uri $healthUrl -Method Get -TimeoutSec 3
        return $response.data.status -eq "ready"
    }
    catch {
        return $false
    }
}

function Show-ApiLogTail {
    if ($stdout -and (Test-Path $stdout)) {
        Write-Host "`n--- Potongan log API (stdout) ---" -ForegroundColor Yellow
        Get-Content $stdout -Tail 80 | ForEach-Object { Write-Host $_ }
    }
    if ($stderr -and (Test-Path $stderr)) {
        Write-Host "`n--- Potongan log API (stderr) ---" -ForegroundColor Yellow
        Get-Content $stderr -Tail 80 | ForEach-Object { Write-Host $_ }
    }
}

try {
    if (-not $SkipMigrate) {
        Write-Host "[1/6] Menjalankan migrasi database..." -ForegroundColor Cyan
        & go run ./cmd/migrate
        if ($LASTEXITCODE -ne 0) { throw "Migrasi database gagal." }
    }
    else {
        Write-Host "[1/6] Migrasi dilewati sesuai opsi." -ForegroundColor DarkGray
    }

    Write-Host "[2/6] Memeriksa kompatibilitas skema mutasi kas..." -ForegroundColor Cyan
    & go run ./cmd/qa-preflight
    if ($LASTEXITCODE -ne 0) { throw "Pemeriksaan awal database gagal." }

    if ($UseRunningApi) {
        Write-Host "[3/6] Menggunakan API yang sudah berjalan di $origin..." -ForegroundColor Yellow
        if (-not (Test-ApiReady)) {
            throw "API belum siap di $healthUrl. Hapus opsi -UseRunningApi agar skrip menjalankan API baru dari source saat ini."
        }
    }
    else {
        Write-Host "[3/6] Menjalankan API baru dari source saat ini pada port $apiPort..." -ForegroundColor Cyan
        if (Test-ApiReady) {
            throw "Port $apiPort sudah digunakan API lain. Jalankan ulang tanpa -BaseUrl agar port kosong dipilih otomatis."
        }
        $env:HTTP_ADDR = ":$apiPort"
        $apiProcess = Start-Process -FilePath "go" -ArgumentList @("run", "./cmd/api") -WorkingDirectory $ProjectRoot -PassThru -RedirectStandardOutput $stdout -RedirectStandardError $stderr
        $startedApi = $true
        $ready = $false
        for ($attempt = 1; $attempt -le 90; $attempt++) {
            Start-Sleep -Seconds 1
            if (Test-ApiReady) { $ready = $true; break }
            if ($apiProcess.HasExited) {
                Show-ApiLogTail
                throw "API berhenti sebelum siap."
            }
        }
        if (-not $ready) {
            Show-ApiLogTail
            throw "API belum siap setelah 90 detik."
        }
    }

    Write-Host "[4/6] Menjalankan skenario end-to-end Kafe & Restoran..." -ForegroundColor Cyan
    $env:QA_BASE_URL = $BaseUrl
    $env:QA_USERNAME = $Username
    $env:QA_PASSWORD = $Password
    $env:QA_RUN_ID = $runId
    $env:QA_REPORT_DIR = "qa-reports"
    $env:QA_CLOSE_SHIFT = if ($KeepShiftOpen) { "false" } else { "true" }
    & node ./scripts/qa-cafe-restaurant.mjs
    $qaExit = $LASTEXITCODE
    if ($qaExit -ne 0) {
        Show-ApiLogTail
        throw "Pengujian end-to-end gagal. Buka laporan $reportPath"
    }

    if ($SkipDirectDatabaseCheck) {
        Write-Host "[5/6] Verifikasi langsung PostgreSQL dilewati sesuai opsi." -ForegroundColor Yellow
    }
    else {
        Write-Host "[5/6] Memverifikasi ID dan nilai akhir langsung ke PostgreSQL..." -ForegroundColor Cyan
        & go run ./cmd/qa-db-verify -report $reportPath
        if ($LASTEXITCODE -ne 0) { throw "Verifikasi langsung PostgreSQL gagal. Buka laporan $reportPath" }
    }

    Write-Host "[6/6] Pengujian selesai. Data QA tetap tersimpan di database." -ForegroundColor Green
    Write-Host "Run ID  : $runId" -ForegroundColor Green
    Write-Host "API     : $BaseUrl" -ForegroundColor Green
    Write-Host "Laporan : $reportPath" -ForegroundColor Green
    if ($startedApi) {
        Write-Host "Log API : $stdout" -ForegroundColor Green
    }
}
catch {
    if ($startedApi) {
        Show-ApiLogTail
    }
    throw
}
finally {
    $env:QA_BASE_URL = $originalBaseUrl
    $env:QA_USERNAME = $originalUsername
    $env:QA_PASSWORD = $originalPassword
    $env:QA_RUN_ID = $originalRunId
    $env:QA_REPORT_DIR = $originalReportDir
    $env:QA_CLOSE_SHIFT = $originalCloseShift
    $env:DATABASE_URL = $originalDatabaseUrl
    $env:HTTP_ADDR = $originalHttpAddr
    if ($startedApi -and $apiProcess -and -not $KeepApiRunning) {
        Write-Host "Menghentikan API pengujian..." -ForegroundColor DarkGray
        if ($env:OS -eq "Windows_NT") {
            & taskkill /PID $apiProcess.Id /T /F 2>$null | Out-Null
        }
        else {
            Stop-Process -Id $apiProcess.Id -Force -ErrorAction SilentlyContinue
        }
    }
}
