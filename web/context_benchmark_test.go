package web

import (
	"io"
	"net/http"
	"testing"
)

type benchmarkWriter struct{}

func (benchmarkWriter) Header() http.Header                  { return make(http.Header) }
func (benchmarkWriter) Write(body []byte) (int, error)       { return len(body), nil }
func (benchmarkWriter) WriteHeader(int)                      {}
func (benchmarkWriter) WriteString(body string) (int, error) { return len(body), nil }

type benchmarkUncachedWriter struct{ http.ResponseWriter }

func (w benchmarkUncachedWriter) WriteString(body string) (int, error) {
	if writer, ok := w.ResponseWriter.(io.StringWriter); ok {
		return writer.WriteString(body)
	}
	return w.Write([]byte(body))
}

func BenchmarkResponseWriterWriteStringCached(b *testing.B) {
	underlying := benchmarkWriter{}
	writer := &responseWriter{ResponseWriter: underlying, stringWriter: underlying}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := writer.WriteString("ok"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkResponseWriterWriteStringUncached(b *testing.B) {
	underlying := benchmarkWriter{}
	writer := benchmarkUncachedWriter{ResponseWriter: underlying}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := writer.WriteString("ok"); err != nil {
			b.Fatal(err)
		}
	}
}
