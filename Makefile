.PHONY: ui build run test vet clean

# Build the frontend bundle into web/ui/dist (embedded by the Go build).
ui:
	cd web/ui && npm install && npm run build

# Build the single binary.
build:
	go build -o bin/mapriv .

# Build everything and start the server.
run: build
	./bin/mapriv

test:
	go test ./... -count=1

vet:
	go vet ./...

clean:
	rm -rf bin web/ui/dist
