// This localhost-only fixture exercises the production HTTP download handler.
// Authentication and remote content are injected fixtures, NOT production evidence.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
)

type fixtureReader struct{}

func (fixtureReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func main() {
	root := "build/native-download-preview"
	if err := os.MkdirAll(root, 0700); err != nil {
		log.Fatal(err)
	}
	h := api.NewFileDownloadHandler(func(ctx context.Context, user hosts.User, host, remote, destination string) (int64, string, error) {
		if host != "fixture-a" || !strings.HasPrefix(remote, "/fixture/large-") || !strings.HasSuffix(remote, ".bin") {
			return 0, "", errors.New("fixture path denied")
		}
		mib, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(remote, "/fixture/large-"), ".bin"))
		if err != nil || (mib != 16 && mib != 32 && mib != 64 && mib != 128) {
			return 0, "", errors.New("fixture size denied")
		}
		file, err := os.OpenFile(destination, os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return 0, "", err
		}
		defer file.Close()
		digest := sha256.New()
		size, err := io.CopyBuffer(io.MultiWriter(file, digest), io.LimitReader(fixtureReader{}, int64(mib)<<20), make([]byte, 64<<10))
		return size, hex.EncodeToString(digest.Sum(nil)), err
	})
	h.TempDir = root
	g := server.NewGateway(server.Config{Authenticate: func(context.Context, *http.Request) (server.Principal, error) {
		return server.Principal{ID: "local-fixture", Role: "member"}, nil
	}, Authorize: func(context.Context, server.Principal, *http.Request) error { return nil }})
	g.API().GET("/hosts/:hostId/files/download", h.Serve)
	log.Print("LOCAL_FIXTURE download preview on 127.0.0.1:5180; no production access")
	log.Fatal(http.ListenAndServe("127.0.0.1:5180", g))
}
