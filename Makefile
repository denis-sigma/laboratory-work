.PHONY: generate migrate run test test-integration lint

generate:
	go install google.golang.org/protobuf/cmd/protoc-gen-go google.golang.org/grpc/cmd/protoc-gen-go-grpc go.uber.org/mock/mockgen
	go tool oapi-codegen \
		-generate types,chi-server \
		-package api \
		-o internal/generated/api.gen.go \
		contracts/openapi/trip-service.openapi.yaml
	tool_bin="$$(go env GOBIN)"; \
	if [ -z "$$tool_bin" ]; then tool_bin="$$(go env GOPATH)/bin"; fi; \
	export PATH="$$tool_bin:$$PATH"; \
	protoc \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		-I contracts/proto \
		contracts/proto/trip/v1/trip_service.proto \
		contracts/proto/push/v1/push.proto && go generate ./...

migrate:
	set -a; . ./.env; set +a; \
	go tool goose -dir migrations postgres "$$DATABASE_URL" up

run:
	set -a; . ./.env; set +a; \
	go run ./cmd/trip-service

test:
	go test -race -cover ./...

test-integration:
	set -a; . ./.env; set +a; \
	go test -race -tags=integration ./...

lint:
	golangci-lint run
