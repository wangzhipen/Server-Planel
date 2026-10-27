package api

import (
	"compress/gzip"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
)

// writeLargeJSON sends a large response (a probe's day of results, the map)
// gzip-compressed when the client accepts it: hundreds of kilobytes of JSON
// shrink about tenfold, which matters on a slow link.
func writeLargeJSON(c *gin.Context, status int, payload any) {
	if !strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
		c.JSON(status, payload)
		return
	}
	header := c.Writer.Header()
	header.Set("Content-Type", "application/json; charset=utf-8")
	header.Set("Content-Encoding", "gzip")
	header.Add("Vary", "Accept-Encoding")
	header.Del("Content-Length")
	c.Status(status)
	writer, _ := gzip.NewWriterLevel(c.Writer, gzip.BestSpeed)
	_ = json.NewEncoder(writer).Encode(payload)
	_ = writer.Close()
}
