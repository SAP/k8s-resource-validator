test: ## Tests .
	go test ./pkg/... -coverprofile cover.out

build: ## Build the CLI
	go build -o bin/ ./cmd/k8s-resource-validator
