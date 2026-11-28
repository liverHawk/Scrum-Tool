.PHONY: proto dev-backend dev-frontend test

proto:
	@# Clear old output first, so a removed or renamed .proto leaves no stale file that registers the same types twice.
	rm -rf backend/gen/jira frontend/src/gen/jira
	@mkdir -p backend/gen frontend/src/gen
	protoc -I proto \
		--go_out=backend/gen --go_opt=paths=source_relative \
		--connect-go_out=backend/gen --connect-go_opt=paths=source_relative \
		--plugin=protoc-gen-es=./frontend/node_modules/.bin/protoc-gen-es \
		--es_out=frontend/src/gen --es_opt=target=ts \
		proto/jira/v1/*.proto

# Loads ../.env (if present) into the environment first; Go does not read .env by itself.
dev-backend:
	cd backend && set -a && { [ ! -f ../.env ] || . ../.env; } && set +a && go run ./cmd/server

dev-frontend:
	cd frontend && npm start

test:
	cd backend && go test -v ./...
	cd frontend && npm run i18n:check
	cd frontend && npm run build
