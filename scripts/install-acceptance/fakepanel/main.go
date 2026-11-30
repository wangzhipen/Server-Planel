package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net/http"
	"os"
	"time"
)

func main() {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"ok":true}`)) })
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	t := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour * 99)}
	c, _ := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	s := &http.Server{Addr: ":" + os.Getenv("PANEL_HTTPS_PORT"), Handler: h, TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{c}, PrivateKey: k}}}}
	go func() { panic(s.ListenAndServeTLS("", "")) }()
	panic(http.ListenAndServe(os.Getenv("PANEL_V4_BIND"), h))
}
