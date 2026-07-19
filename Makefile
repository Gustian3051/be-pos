.PHONY: run migrate seed-grocery test swagger verify qa-cafe qa-db-verify

run:
	go run ./cmd/api

migrate:
	go run ./cmd/migrate

seed-grocery:
	@test -n "$(OWNER_USERNAME)" || (echo "OWNER_USERNAME wajib diisi" && exit 2)
	go run ./cmd/seed-grocery-products -username "$(OWNER_USERNAME)"

test:
	go test ./... -race

swagger:
	swag init -g cmd/api/main.go -o docs --parseInternal --outputTypes go,json,yaml

verify: swagger
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test ./... -race
	go build ./cmd/api ./cmd/migrate ./cmd/qa-db-verify

qa-cafe:
	@test -n "$(QA_PASSWORD)" || (echo "QA_PASSWORD wajib diisi" && exit 2)
	node ./scripts/qa-cafe-restaurant.mjs

qa-db-verify:
	@test -n "$(QA_REPORT)" || (echo "QA_REPORT wajib diisi" && exit 2)
	go run ./cmd/qa-db-verify -report "$(QA_REPORT)"
