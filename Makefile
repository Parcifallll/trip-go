include .env
export

.PHONY: infra-start infra-stop cluster-start cluster-connect get-pods migrate-create migrate migrate-down migrate-status run generate generate-openapi generate-proto generate-mockgen test test-integration lint

infra-start: ## Запустить инфраструктуру
	tripgoctl environment start
	# перейти в WD для WSL: cd /mnt/c/Users/89307/GolandProjects/trip-go

infra-stop: ## Остановить инфраструктуру
	tripgoctl environment stop

cluster-start: ## один раз на машине
	tripgoctl cluster start

cluster-connect:  ## адреса и ссылки на веб-интерфейсы
	tripgoctl connect

get-pods:
	kubectl get pods -n tripgo-lab-03

migrate-create: ## Создать SQL-миграцию с порядковым номером
	go tool goose -s -dir migrations create "$(NAME)" sql

migrate: ## Применить миграции к БД
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down: ## Откатить последнюю миграцию
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down

migrate-status: ## Статус миграций
	go tool goose -dir migrations postgres "$(DATABASE_URL)" status

run: ## Запустить сервис локально
	go run cmd/service/main.go

generate: generate-openapi generate-proto generate-mockgen ## Все генерации

generate-openapi: ## Сгенерировать типы и интерфейсы из OpenAPI
	go tool oapi-codegen \
    	  -generate types,chi-server \
    	  -package api \
    	  -o internal/generated/api.gen.go \
    	  contracts/openapi/trip-service.openapi.yaml

generate-proto:
	protoc \
	  --plugin=protoc-gen-go="$$(go tool -n protoc-gen-go)" \
	  --plugin=protoc-gen-go-grpc="$$(go tool -n protoc-gen-go-grpc)" \
	  --go_out=internal/generated --go_opt=paths=source_relative \
	  --go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
	  -I contracts/proto \
	  contracts/proto/trip/v1/trip_service.proto \
	  contracts/proto/push/v1/push.proto

generate-mockgen:
	go generate ./...

test:
	go test -race -count=1 -coverpkg=./internal/usecase/...,./internal/domain/... -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -n 1

test-integration:
	go test -race -count=1 -tags=integration ./...

lint:
	golangci-lint fmt
	golangci-lint run