.PHONY: build run test clean migrate-up migrate-down migrate-status templ

build: generate
	go build -o mailaroo ./cmd/mailaroo

run: build
	./mailaroo

test: generate
	go test ./...

clean:
	rm -f mailaroo static/css/output.css internal/docs/embedded/docs_index.json
	find . -name "*_templ.go" -delete

generate:
	go generate ./...

docker-build:
	docker build -t mailaroo .

tailwind-watch:
	tailwindcss -i ./static/css/input.css -o ./static/css/output.css --watch

migrate-up:
	@echo "Running migrations..."
	go run ./cmd/mailaroo migrate up

migrate-down:
	@echo "Rolling back migration..."
	go run ./cmd/mailaroo migrate down

migrate-status:
	go run ./cmd/mailaroo migrate status