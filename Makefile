IMAGE   := torrent-stream
CONTAINER := torrent-stream

.PHONY: run build test lint clean docker-up docker-stop docker-logs

run:
	go run ./cmd/server

build:
	go build -o bin/torrent-stream ./cmd/server

test:
	go test ./...

lint:
	go vet ./...

clean:
	rm -rf bin/ data/

docker-up:
	docker stop $(CONTAINER) 2>/dev/null || true
	docker rm   $(CONTAINER) 2>/dev/null || true
	docker build -t $(IMAGE) .
	mkdir -p data
	docker run -d \
		--name $(CONTAINER) \
		-p 8080:8080 \
		-v "$(PWD)/data:/data" \
		$(IMAGE)
	@echo "running at http://localhost:8080"

docker-stop:
	docker stop $(CONTAINER) && docker rm $(CONTAINER)

docker-logs:
	docker logs -f $(CONTAINER)
