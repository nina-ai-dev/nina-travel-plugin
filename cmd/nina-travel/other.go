//go:build !wasip1

// nina-travel-plugin is a WASM module only (main.go): GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared ./cmd/nina-travel.
package main

func main() {
	println("nina-travel-plugin is a WASM module for Nina: GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared")
}
