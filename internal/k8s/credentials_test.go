package k8s

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestTokenExpiryAndCAExpiry(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1893456000}`))
	if got := tokenExpiry("h." + payload + ".s"); !got.Equal(time.Unix(1893456000, 0)) {
		t.Fatalf("exp: %v", got)
	}
	if !tokenExpiry("h." + base64.RawURLEncoding.EncodeToString([]byte(`{}`)) + ".s").IsZero() {
		t.Fatal("a token without exp does not expire")
	}
	service, _, cluster := newTestService(t)
	if caExpiry(cluster.CA).IsZero() {
		t.Fatal("the test CA has an expiry")
	}
	client, _ := service.client(context.Background(), cluster)
	certificate, err := client.ServerCertificate(context.Background())
	if err != nil || certificate.NotAfter.IsZero() {
		t.Fatalf("server certificate: %v", err)
	}
}

// Reminders fire 30 and 7 days ahead and clear when the credential is
// renewed.
func TestExpiryReminders(t *testing.T) {
	service, _, cluster := newTestService(t)
	now := time.Now()
	service.Now = func() time.Time { return now }
	var notes []string
	service.Notify = func(level, title, text string, resolved bool) { notes = append(notes, level+" "+title) }
	ctx := context.Background()
	cluster.ServerCertExpires = now.Add(20 * 24 * time.Hour)
	service.evaluateExpiry(ctx, cluster)
	cluster.ServerCertExpires = now.Add(5 * 24 * time.Hour)
	service.evaluateExpiry(ctx, cluster)
	service.evaluateExpiry(ctx, cluster)
	if len(notes) != 2 || !strings.HasPrefix(notes[0], "warning") || !strings.HasPrefix(notes[1], "error") {
		t.Fatalf("one reminder at 30 days and one at 7: %v", notes)
	}
	cluster.ServerCertExpires = now.Add(365 * 24 * time.Hour)
	service.evaluateExpiry(ctx, cluster)
	if len(notes) != 4 {
		t.Fatalf("a renewal resolves both: %v", notes)
	}
}

// The panel renews its token: a new Secret, checked before it is stored,
// and the old one deleted (which revokes the old token).
func TestTokenRotation(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/api/v1/namespaces/"+SystemNamespace+"/secrets/"+TokenSecret] = map[string]any{"metadata": map[string]any{"name": TokenSecret}}
	client, _ := service.client(context.Background(), cluster)
	cluster.TokenIssued = time.Now().Add(-100 * 24 * time.Hour)
	if !service.checkCredentials(context.Background(), &cluster, client) {
		t.Fatal("credentials checked")
	}
	if !strings.HasPrefix(cluster.TokenSecret, TokenSecret+"-") || time.Since(cluster.TokenIssued) > time.Minute {
		t.Fatalf("renewed: %+v", cluster)
	}
	stored, _, _ := service.Store.Get(context.Background(), cluster.ID)
	if stored.TokenSecret != cluster.TokenSecret {
		t.Fatal("the new token is stored")
	}
	if api.memory.objects["/api/v1/namespaces/"+SystemNamespace+"/secrets/"+TokenSecret] != nil {
		t.Fatal("the old token's Secret is deleted")
	}
}
