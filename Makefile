# 麦浪 AI Workspace · 开发命令
# 用法: make <target>

SHELL := /bin/bash
SERVER_DIR := mailang-server
WEB_DIR := mailang-web

.DEFAULT_GOAL := help

help: ## 显示可用命令
	@echo "麦浪 AI Workspace"
	@echo ""
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

install: ## 安装前后端依赖
	cd $(SERVER_DIR) && go mod download
	cd $(WEB_DIR) && pnpm install

dev-server: ## 启动 Go 后端 (http://localhost:8787)
	cd $(SERVER_DIR) && go run ./cmd/api

dev-web: ## 启动前端 (http://localhost:5173)
	cd $(WEB_DIR) && pnpm dev

dev: ## 一键启动前后端（等待就绪，Ctrl+C 一起停）
	@bash scripts/dev.sh

build: build-server build-web ## 构建前后端

build-server:
	cd $(SERVER_DIR) && go build -o bin/mailang-server ./cmd/api

build-web:
	cd $(WEB_DIR) && pnpm build

test: ## 运行后端测试
	cd $(SERVER_DIR) && go test ./...

lint: ## 检查代码
	cd $(SERVER_DIR) && go vet ./...
	cd $(WEB_DIR) && pnpm typecheck

up: ## Docker Compose 一键启动（PostgreSQL + 后端 + 前端）
	docker compose -f deployments/docker-compose.yml up -d --build

down: ## 停止并移除容器
	docker compose -f deployments/docker-compose.yml down

logs: ## 查看容器日志
	docker compose -f deployments/docker-compose.yml logs -f

clean: ## 清理构建产物（保留数据库）
	rm -rf $(SERVER_DIR)/bin $(WEB_DIR)/dist

backup: ## 备份数据库到 backups/（SQLite 用在线备份，PostgreSQL 用 pg_dump）
	@bash scripts/backup.sh

restore: ## 从备份恢复：make restore FILE=backups/xxx.db（需先停服务）
	@if [ -z "$(FILE)" ]; then echo "用法：make restore FILE=backups/mailang-xxx.db"; exit 1; fi
	@bash scripts/restore.sh "$(FILE)"

backups: ## 列出已有备份
	@ls -lht backups/ 2>/dev/null | head -20 || echo "还没有备份（make backup 生成）"

reset-db: ## 删除本地 SQLite 数据库（会重建演示数据）
	rm -f $(SERVER_DIR)/data/mailang.db

.PHONY: help install dev-server dev-web dev build build-server build-web test lint up down logs clean reset-db backup restore backups
