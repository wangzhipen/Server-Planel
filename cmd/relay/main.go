// Command relay runs the standalone V8 Relay. It intentionally requires TLS
// material in production; use Server directly with an httptest server for
// protocol tests instead of weakening this process boundary.
package main

import (
	"crypto/tls"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/relay"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func main() {
	certFile, keyFile := os.Getenv("V8_RELAY_TLS_CERT"), os.Getenv("V8_RELAY_TLS_KEY")
	if err := relay.ValidateTLSConfig(certFile, keyFile, strings.EqualFold(os.Getenv("V8_RELAY_TEST_MODE"), "true")); err != nil {
		log.Fatal(err)
	}
	panelCredential := strings.TrimSpace(os.Getenv("V8_RELAY_PANEL_CREDENTIAL"))
	if panelCredential == "" {
		log.Fatal("V8_RELAY_PANEL_CREDENTIAL is required")
	}
	nodeID := os.Getenv("V8_RELAY_NODE_ID")
	if nodeID == "" {
		nodeID = "relay-primary"
	}
	broker, err := relay.NewBroker(relay.Limits{}, remote.DefaultTargetPolicy(), []relay.Endpoint{{NodeID: nodeID, URL: "https://" + nodeID}})
	if err != nil {
		log.Fatal(err)
	}
	server, err := relay.NewServer(relay.ServerConfig{Broker: broker, PanelCredential: panelCredential, NodeID: nodeID})
	if err != nil {
		log.Fatal(err)
	}
	listen := os.Getenv("V8_RELAY_LISTEN")
	if listen == "" {
		listen = ":443"
	}
	httpServer := &http.Server{Addr: listen, Handler: server, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 0, WriteTimeout: 0, IdleTimeout: 120 * time.Second, ErrorLog: serverErrorLog(), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}}
	log.Printf("v8 relay node=%s listening on %s", nodeID, listen)
	if err := httpServer.ListenAndServeTLS(certFile, keyFile); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
