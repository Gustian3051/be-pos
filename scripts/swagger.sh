#!/bin/sh
# Menghasilkan ulang dokumentasi Swagger dari anotasi kode.
set -eu
cd "$(dirname "$0")/.."
go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g cmd/api/main.go -o docs/swagger --parseInternal --outputTypes go,json,yaml
