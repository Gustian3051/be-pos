.PHONY: run migrate test swagger verify

run:
	go run ./cmd/api

migrate:
	go run ./cmd/migrate

test:
	go test ./... -race

swagger:
	swag init -g cmd/api/main.go -o docs --parseInternal --outputTypes go,json,yaml

verify: swagger
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test ./... -race
	go build ./cmd/api ./cmd/migrate
