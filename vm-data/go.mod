// vm-data holds VM images, downloads and instances (gigabytes, and guest
// tooling that can contain .go files). This module boundary keeps
// `go build ./...` and `go test ./...` of the panel out of it.
module vmdata

go 1.22
