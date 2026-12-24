package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func RevalidatedJSON(c *gin.Context, body any) {
	raw, ok := encoded(c, body)
	if !ok {
		return
	}
	tag := tagOf(raw)
	if NotModified(c, tag) {
		return
	}
	writeTagged(c, tag, raw)
}

func TaggedJSON(c *gin.Context, tag string, body any) {
	if raw, ok := encoded(c, body); ok {
		writeTagged(c, tag, raw)
	}
}

func NotModified(c *gin.Context, tag string) bool {
	if !matchesTag(c.GetHeader("If-None-Match"), tag) {
		return false
	}
	setTag(c, tag)
	c.Status(http.StatusNotModified)
	c.Writer.WriteHeaderNow()
	return true
}

func TagOf(v any) (string, error) {
	raw, err := json.Marshal(v)
	return tagOf(raw), err
}

func tagOf(raw []byte) string {
	sum := sha256.Sum256(raw)
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`
}

func encoded(c *gin.Context, body any) ([]byte, bool) {
	raw, err := json.Marshal(body)
	if err != nil {
		_ = c.Error(err)
		AbortError(c, http.StatusInternalServerError, "internal", "internal error")
		return nil, false
	}
	return raw, true
}

func writeTagged(c *gin.Context, tag string, raw []byte) {
	setTag(c, tag)
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func setTag(c *gin.Context, tag string) {
	c.Header("Cache-Control", "private, no-cache")
	c.Header("Vary", "Authorization, Cookie")
	c.Header("ETag", tag)
}

func matchesTag(header, tag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(tag, "W/") {
			return true
		}
	}
	return false
}
