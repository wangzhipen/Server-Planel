package api

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	pluginservice "github.com/dapenginfo/server-panel-v4/internal/service/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

const trustManifest = `{"name":"Metrics","version":"1.0.0","type":"monitoring","frontend":true,"permissions":["host.read"]}`

func pluginTrustEngine(t *testing.T, role string) (*gin.Engine, ed25519.PrivateKey, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Role: role})
		c.Next()
	})
	service := pluginservice.NewService(pluginregistry.NewService(nil), pluginHandlerMCP{}, nil)
	RegisterPluginRoutes(engine.Group("/api/v8"), NewPluginHandler(service).WithTrust(settings.NewService(memorySettings{}), nil))
	key := ed25519.NewKeyFromSeed([]byte(strings.Repeat("k", ed25519.SeedSize)))
	return engine, key, base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

func pluginCall(engine *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	data, _ := json.Marshal(body)
	request := httptest.NewRequest(method, path, strings.NewReader(string(data)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	return recorder
}

func signedText(t *testing.T, key ed25519.PrivateKey, publisher, manifest string) string {
	t.Helper()
	data, err := pluginregistry.SignManifest(key, publisher, []byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPluginSigningVerifiesRefusesAndRecordsSigner(t *testing.T) {
	engine, key, public := pluginTrustEngine(t, "admin")
	pkg := signedText(t, key, "acme", trustManifest)

	// Before the publisher is trusted the preview says so, and install works
	// because unsigned plugins are allowed by default.
	preview := pluginCall(engine, http.MethodPost, "/api/v8/plugins/preview", gin.H{"manifestText": pkg})
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"state":"unknownPublisher"`) {
		t.Fatalf("preview = %d %s", preview.Code, preview.Body.String())
	}

	bad := pluginCall(engine, http.MethodPut, "/api/v8/plugin-trust", gin.H{"requireSigned": true, "publishers": []gin.H{{"name": "acme", "publicKey": "short"}}})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("bad key = %d %s", bad.Code, bad.Body.String())
	}
	saved := pluginCall(engine, http.MethodPut, "/api/v8/plugin-trust", gin.H{"requireSigned": true, "publishers": []gin.H{{"name": "acme", "publicKey": public}}})
	if saved.Code != http.StatusOK || !strings.Contains(saved.Body.String(), `"requireSigned":true`) || !strings.Contains(saved.Body.String(), pluginregistry.KeyFingerprint(public)) {
		t.Fatalf("trust = %d %s", saved.Code, saved.Body.String())
	}

	// A bare manifest is refused now that signatures are required.
	unsigned := pluginCall(engine, http.MethodPost, "/api/v8/plugins", gin.H{"manifestText": trustManifest})
	if unsigned.Code != http.StatusForbidden || !strings.Contains(unsigned.Body.String(), `"state":"unsigned"`) {
		t.Fatalf("unsigned = %d %s", unsigned.Code, unsigned.Body.String())
	}
	legacy := pluginCall(engine, http.MethodPost, "/api/v8/plugins", gin.H{"manifest": json.RawMessage(trustManifest)})
	if legacy.Code != http.StatusForbidden {
		t.Fatalf("legacy object = %d %s", legacy.Code, legacy.Body.String())
	}

	// A tampered package is refused.
	var tampered pluginregistry.Package
	_ = json.Unmarshal([]byte(pkg), &tampered)
	tampered.Manifest = strings.Replace(tampered.Manifest, "host.read", "host.write", 1)
	text, _ := json.Marshal(tampered)
	refused := pluginCall(engine, http.MethodPost, "/api/v8/plugins", gin.H{"manifestText": string(text)})
	if refused.Code != http.StatusForbidden || !strings.Contains(refused.Body.String(), `"state":"invalid"`) {
		t.Fatalf("tampered = %d %s", refused.Code, refused.Body.String())
	}
	if preview := pluginCall(engine, http.MethodPost, "/api/v8/plugins/preview", gin.H{"manifestText": string(text)}); !strings.Contains(preview.Body.String(), `"state":"invalid"`) {
		t.Fatalf("tampered preview = %s", preview.Body.String())
	}

	// The genuine package installs and the list names its signer.
	installed := pluginCall(engine, http.MethodPost, "/api/v8/plugins", gin.H{"manifestText": pkg})
	if installed.Code != http.StatusCreated || !strings.Contains(installed.Body.String(), `"signer":"acme"`) || !strings.Contains(installed.Body.String(), `"state":"verified"`) {
		t.Fatalf("install = %d %s", installed.Code, installed.Body.String())
	}
	list := pluginCall(engine, http.MethodGet, "/api/v8/plugins", nil)
	if !strings.Contains(list.Body.String(), `"signer":"acme"`) {
		t.Fatalf("list = %s", list.Body.String())
	}

	// Relaxing the policy lets an unsigned update replace it; the signer goes.
	pluginCall(engine, http.MethodPut, "/api/v8/plugin-trust", gin.H{"requireSigned": false, "publishers": []gin.H{{"name": "acme", "publicKey": public}}})
	update := pluginCall(engine, http.MethodPost, "/api/v8/plugins", gin.H{"manifestText": strings.Replace(trustManifest, "1.0.0", "1.1.0", 1), "replace": true})
	if update.Code != http.StatusOK || strings.Contains(update.Body.String(), `"signer"`) {
		t.Fatalf("unsigned update = %d %s", update.Code, update.Body.String())
	}
	trust := pluginCall(engine, http.MethodGet, "/api/v8/plugin-trust", nil)
	if trust.Code != http.StatusOK || !strings.Contains(trust.Body.String(), `"name":"acme"`) || !strings.Contains(trust.Body.String(), `"requireSigned":false`) {
		t.Fatalf("trust read = %d %s", trust.Code, trust.Body.String())
	}
}

func TestPluginTrustIsAdminOnly(t *testing.T) {
	engine, _, public := pluginTrustEngine(t, "member")
	if got := pluginCall(engine, http.MethodGet, "/api/v8/plugin-trust", nil); got.Code != http.StatusForbidden {
		t.Fatalf("member read = %d", got.Code)
	}
	if got := pluginCall(engine, http.MethodPut, "/api/v8/plugin-trust", gin.H{"requireSigned": false, "publishers": []gin.H{{"name": "evil", "publicKey": public}}}); got.Code != http.StatusForbidden {
		t.Fatalf("member write = %d", got.Code)
	}
}

func TestPluginInstallWithoutTrustStoreStaysUnsigned(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Role: "admin"})
		c.Next()
	})
	RegisterPluginRoutes(engine.Group("/api/v8"), NewPluginHandler(pluginservice.NewService(pluginregistry.NewService(nil), pluginHandlerMCP{}, nil)))
	if got := pluginCall(engine, http.MethodPost, "/api/v8/plugins", gin.H{"manifestText": trustManifest}); got.Code != http.StatusCreated {
		t.Fatalf("install = %d %s", got.Code, got.Body.String())
	}
	if got := pluginCall(engine, http.MethodPut, "/api/v8/plugin-trust", gin.H{"requireSigned": true, "publishers": []gin.H{}}); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("trust without store = %d", got.Code)
	}
	if got := pluginCall(engine, http.MethodPost, "/api/v8/plugins", gin.H{"manifestText": "  "}); got.Code != http.StatusBadRequest {
		t.Fatalf("empty = %d", got.Code)
	}
}
