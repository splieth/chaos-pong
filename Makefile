BINARY_NAME  := chaos-pong
CLIENT_DIR   := client
SERVER_DIR   := server

MOTO_IMAGE   := motoserver/moto:5.2.7
MOTO_PORT    := 5055

.PHONY: all build test test-moto run client server dashboard dashboard-down fmt vet clean help

all: test build ## Run tests and build

# ── Build ────────────────────────────────────────────────────

build: ## Build the single-player game
	@echo "Building $(BINARY_NAME)..."
	@go build -o $(BINARY_NAME) -v

build-client: ## Build the multiplayer client
	@echo "Building client..."
	@go build -o $(CLIENT_DIR)/$(CLIENT_DIR) -v ./$(CLIENT_DIR)

build-server: ## Build the multiplayer server
	@echo "Building server..."
	@go build -o $(SERVER_DIR)/$(SERVER_DIR) -v ./$(SERVER_DIR)

build-all: build build-client build-server ## Build all binaries

# ── Run ──────────────────────────────────────────────────────

run: build ## Build and run the single-player game, flags go in ARGS
	@./$(BINARY_NAME) $(ARGS)

client: build-client ## Build and run the multiplayer client, flags go in ARGS
	@./$(CLIENT_DIR)/$(CLIENT_DIR) $(ARGS)

server: build-server ## Build and run the multiplayer server, flags go in ARGS
	@./$(SERVER_DIR)/$(SERVER_DIR) $(ARGS)

# ── Dashboard ────────────────────────────────────────────────

dashboard: ## Start Prometheus and Grafana at localhost:3000, needs Docker
	@docker compose -f monitoring/compose.yaml up -d
	@echo "Dashboard: http://localhost:3000, start the game with ARGS=\"-metrics-addr :9321\""

dashboard-down: ## Stop Prometheus and Grafana
	@docker compose -f monitoring/compose.yaml down

# ── Quality ──────────────────────────────────────────────────

test: ## Run all tests
	@go test ./...

test-v: ## Run all tests (verbose)
	@go test -v ./...

test-moto: ## Test the AWS provider against a simulated AWS, needs Docker
	@docker run -d --rm --name chaos-pong-moto -p 127.0.0.1:$(MOTO_PORT):5000 $(MOTO_IMAGE) > /dev/null
	@until curl -s -o /dev/null http://127.0.0.1:$(MOTO_PORT)/moto-api/; do sleep 0.2; done
	@MOTO_URL=http://127.0.0.1:$(MOTO_PORT) go test -count=1 -run Moto -v ./chaos/aws; \
		status=$$?; docker stop chaos-pong-moto > /dev/null; exit $$status

test-cover: ## Run tests with coverage report
	@go test -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out
	@rm -f coverage.out

fmt: ## Format all Go source files
	@gofmt -s -w .

vet: ## Run static analysis
	@go vet ./...

lint: fmt vet ## Format and vet

# ── Misc ─────────────────────────────────────────────────────

clean: ## Remove build artifacts
	@rm -f $(BINARY_NAME)
	@rm -f $(CLIENT_DIR)/$(CLIENT_DIR)
	@rm -f $(SERVER_DIR)/$(SERVER_DIR)
	@echo "Clean."

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2}'
