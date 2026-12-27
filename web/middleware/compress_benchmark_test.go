package middleware

import "testing"

func BenchmarkAcceptsGzipSimple(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if !acceptsGzip("gzip") {
			b.Fatal("gzip was not accepted")
		}
	}
}

func BenchmarkAcceptsGzipNegotiated(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if !acceptsGzip("br, gzip;q=0.8") {
			b.Fatal("gzip was not accepted")
		}
	}
}

func BenchmarkAcceptsGzipRejected(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if acceptsGzip("br, gzip;q=0") {
			b.Fatal("gzip was accepted")
		}
	}
}
