package engine

import (
	"bytes"
	"net/http"
	"strconv"
)

// measured tells the length of each answer. A program must not have to wait for
// the end of the connection: Windows sometimes swallows the news that a local
// connection was closed, and the app then showed old things for ever.
func measured(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := &measuredAnswer{ResponseWriter: w, code: http.StatusOK}
		h.ServeHTTP(m, r)
		if !m.through {
			if w.Header().Get("Content-Length") == "" {
				w.Header().Set("Content-Length", strconv.Itoa(m.kept.Len()))
			}
			m.flush()
		}
	})
}

type measuredAnswer struct {
	http.ResponseWriter
	kept    bytes.Buffer
	code    int
	through bool // large, or its length is known already
}

func (m *measuredAnswer) WriteHeader(code int) {
	if !m.through {
		m.code = code
	}
}

func (m *measuredAnswer) Write(b []byte) (int, error) {
	if !m.through && (m.Header().Get("Content-Length") != "" || m.kept.Len()+len(b) > 64<<20) {
		if err := m.flush(); err != nil {
			return 0, err
		}
	}
	if m.through {
		return m.ResponseWriter.Write(b)
	}
	return m.kept.Write(b)
}

func (m *measuredAnswer) flush() error {
	m.through = true
	m.ResponseWriter.WriteHeader(m.code)
	_, err := m.ResponseWriter.Write(m.kept.Bytes())
	m.kept = bytes.Buffer{}
	return err
}
