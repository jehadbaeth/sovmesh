package engine

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestAnswersTellTheirLength(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 100_000)
	for name, c := range map[string]struct {
		h    http.HandlerFunc
		code int
		size int
	}{
		"long":    {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(big); _, _ = w.Write(big) }, 200, 200_000},
		"nothing": {func(http.ResponseWriter, *http.Request) {}, 200, 0},
		"error":   {func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusConflict) }, 409, 3},
		"a file": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "200000")
			_, _ = w.Write(big)
			_, _ = w.Write(big)
		}, 200, 200_000},
	} {
		srv := httptest.NewServer(measured(c.h))
		res := must(http.Get(srv.URL))
		b := must(io.ReadAll(res.Body))
		if res.StatusCode != c.code || len(b) != c.size || res.Header.Get("Content-Length") != strconv.Itoa(c.size) {
			t.Error(name, res.StatusCode, len(b), res.Header)
		}
		srv.Close()
	}
}
