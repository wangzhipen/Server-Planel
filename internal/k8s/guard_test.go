package k8s

import (
	"errors"
	"testing"
)

func TestAllowPath(t *testing.T) {
	allowed := []struct{ method, path string }{
		{"GET", "/version"},
		{"GET", "/api/v1"},
		{"GET", "/apis/apps"},
		{"GET", "/apis/apps/v1"},
		{"GET", "/api/v1/nodes"},
		{"GET", "/api/v1/namespaces"},
		{"GET", "/api/v1/namespaces/default"},
		{"GET", "/api/v1/namespaces/default/pods"},
		{"GET", "/api/v1/namespaces/default/pods/web-1/log"},
		{"POST", "/api/v1/namespaces/default/pods/web-1/exec"},
		{"PATCH", "/apis/apps/v1/namespaces/default/deployments/web"},
		{"PUT", "/apis/apps/v1/namespaces/default/deployments/web/scale"},
		{"POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"},
		{"GET", "/api/v1/namespaces/server-panel-system/services/prometheus-server/proxy"},
	}
	for _, c := range allowed {
		if err := AllowPath(c.method, c.path, nil); err != nil {
			t.Errorf("%s %s denied: %v", c.method, c.path, err)
		}
	}
	denied := []struct{ method, path string }{
		{"GET", "/api/v1/nodes/n1/proxy"},
		{"GET", "/api/v1/namespaces/default/pods/web-1/proxy"},
		{"GET", "/api/v1/namespaces/default/services/web/proxy"},
		{"POST", "/api/v1/namespaces/default/serviceaccounts/default/token"},
		{"PUT", "/apis/certificates.k8s.io/v1/certificatesigningrequests/c1/approval"},
		{"PUT", "/api/v1/namespaces/kube-system/finalize"},
		{"POST", "/apis/authentication.k8s.io/v1/tokenreviews"},
		{"GET", "/api/v1/namespaces/default/pods/../secrets"},
		{"GET", "/api/v1/namespaces/default/pods/web%2F..%2Fx"},
		{"GET", "/metrics"},
		{"GET", "/logs/"},
		{"DELETE", "/version"},
		{"GET", "/api/v1/namespaces/a/pods/b/c/d"},
		{"GET", "/api/v1/namespaces/default/pods/web-1/portforward"},
	}
	for _, c := range denied {
		if err := AllowPath(c.method, c.path, nil); !errors.Is(err, ErrPathDenied) {
			t.Errorf("%s %s allowed", c.method, c.path)
		}
	}
}
