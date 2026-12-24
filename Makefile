.PHONY: tidy test build-web build-go run-server run-agent docker-up

tidy:
	go mod tidy

test:
	go test -v ./internal/...

build-web:
	cd web && npm ci && npm run build

build-go:
	CGO_ENABLED=0 go build -o bin/wakehub-server ./cmd/server
	CGO_ENABLED=0 go build -o bin/wakehub-agent ./cmd/agent

run-server:
	go run ./cmd/server

run-agent:
	go run ./cmd/agent

docker-up:
	@if [ ! -f .env ]; then echo "缺少 .env，请先运行 ./install.sh 生成配置" >&2; exit 1; fi
	# 模式 1（server + local agent）；模式 2/3 请按 README 模式表带对应 --profile 启动。
	@docker compose --profile server --profile agent up -d --build
