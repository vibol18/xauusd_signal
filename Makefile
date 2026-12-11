.DEFAULT_GOAL := help
COMPOSE ?= docker compose

.PHONY: help up down restart build logs logs-go logs-ai logs-frontend status health smoke train backtest migrate test test-go test-ai test-frontend shell-db shell-redis desktop clean hash

help: ## Show available commands
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-18s\033[0m %s\n", $$1, $$2}'

up: ## Build and start the full stack in the background
	$(COMPOSE) up -d --build

down: ## Stop and remove containers (data volumes are kept)
	$(COMPOSE) down

restart: ## Restart all services
	$(COMPOSE) restart

build: ## Rebuild all images
	$(COMPOSE) build

logs: ## Tail logs from every core service
	$(COMPOSE) logs -f redis python-ai go-backend frontend

logs-go: ## Tail Go backend logs
	$(COMPOSE) logs -f go-backend

logs-ai: ## Tail Python AI logs
	$(COMPOSE) logs -f python-ai

logs-frontend: ## Tail frontend logs
	$(COMPOSE) logs -f frontend

status: ## Show container status and health
	$(COMPOSE) ps

health: ## Fail if any core container is unhealthy
	bash scripts/healthcheck.sh

smoke: ## HTTP end-to-end checks against the running stack
	bash scripts/smoke.sh

train: ## Force a model retrain from stored candles
	$(COMPOSE) exec python-ai python -m app.cli train

backtest: ## Run a historical backtest (ARGS="--days 90 --timeframe M15")
	$(COMPOSE) exec python-ai python -m app.cli backtest $(ARGS)
	@if [ -f backtest_report.json ] && [ -f backtest_report.md ]; then \
		echo "Backtest reports written: backtest_report.json, backtest_report.md"; \
	fi

migrate: ## Apply XAMPP MariaDB migrations manually
	$(COMPOSE) exec go-backend xau-server migrate

test: ## Run every test suite (make test || docker compose run --rm test)
	$(COMPOSE) build test >/dev/null
	$(COMPOSE) run --rm test

test-go: ## Go unit tests
	cd backend/go && go test ./... -race -count=1

test-ai: ## Python unit tests inside the built AI image
	$(COMPOSE) build python-ai >/dev/null
	$(COMPOSE) run --rm --no-deps python-ai python -m pytest tests -q

test-frontend: ## Frontend type check and production build
	cd frontend && npm ci --silent && npx tsc --noEmit && npm run build

shell-db: ## Open a mysql shell against XAMPP MariaDB
	"C:/xampp/mysql/bin/mysql.exe" -u $${MYSQL_ROOT_USER:-root} -p -h 127.0.0.1 $${MYSQL_DATABASE:-xau_signals}

shell-redis: ## Open redis-cli inside Redis
	$(COMPOSE) exec redis redis-cli

desktop: ## Create the GoldSignal desktop shortcut (Windows)
	powershell.exe -NoProfile -ExecutionPolicy Bypass -File launcher/Install-DesktopShortcut.ps1

hash: ## Hash a dashboard password: make hash PASSWORD=mypassword
	@docker run --rm --entrypoint /usr/local/bin/xau-server goldsignal-go-backend hash "$(PASSWORD)"

clean: ## Remove containers AND volumes (destructive)
	$(COMPOSE) down -v --remove-orphans
