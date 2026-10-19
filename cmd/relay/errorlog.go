package main

import (
	"bytes"
	"io"
	"log"
)

// quietTLSWriter drops the per-connection "TLS handshake error" lines that
// internet scanners produce constantly, so real relay events stay readable.
type quietTLSWriter struct{ out io.Writer }

func (w quietTLSWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("TLS handshake error")) {
		return len(p), nil
	}
	return w.out.Write(p)
}

func serverErrorLog() *log.Logger {
	return log.New(quietTLSWriter{out: log.Writer()}, "", log.LstdFlags)
}
