package objstore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestS3ObjectSizeUsesOnlyHeadAndRejectsMissing(t *testing.T) {
	for _, status := range []int{200, 404, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || r.URL.Path != "/b/prefix/backup" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Length", "1234")
				w.WriteHeader(status)
			}))
			defer server.Close()
			size, err := (S3{Endpoint: server.URL, Bucket: "b", Prefix: "prefix", PathStyle: true, Client: server.Client()}).ObjectSize(context.Background(), "backup")
			if status == 200 {
				if err != nil || size != 1234 {
					t.Fatal(size, err)
				}
			} else if err == nil {
				t.Fatal("failed metadata request accepted")
			}
		})
	}
}
