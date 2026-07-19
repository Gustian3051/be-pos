@echo off
setlocal
cd /d "%~dp0"
set /p OWNER_USERNAME=Masukkan nama pengguna akun pemilik toko sembako: 
if "%OWNER_USERNAME%"=="" (
  echo Nama pengguna wajib diisi.
  exit /b 1
)
go run ./cmd/seed-grocery-products -username "%OWNER_USERNAME%"
if errorlevel 1 exit /b %errorlevel%
echo 500 data produk sembako berhasil diproses.
endlocal
