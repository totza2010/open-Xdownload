package httpx

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Media downloads use HTTP/1.1 so concurrent downloads do not share one HTTP/2
// connection; other requests keep HTTP/2.
func TestMediaTransportUsesHTTP1WhereTransportUsesHTTP2(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Proto))
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())

	media, err := MediaTransport("")
	if err != nil {
		t.Fatal(err)
	}
	shared, err := Transport("")
	if err != nil {
		t.Fatal(err)
	}
	if media == shared {
		t.Fatal("MediaTransport returned the shared transport")
	}
	again, err := MediaTransport("")
	if err != nil || again != media {
		t.Fatalf("MediaTransport is not cached: %v", err)
	}

	for _, tc := range []struct {
		name string
		base *http.Transport
		want string
	}{
		{"media", media, "HTTP/1.1"},
		{"shared", shared, "HTTP/2.0"},
	} {
		tr := tc.base.Clone()
		tr.TLSClientConfig = &tls.Config{RootCAs: roots}
		resp, err := (&http.Client{Transport: tr}).Get(server.URL)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		resp.Body.Close()
		tr.CloseIdleConnections()
		if resp.Proto != tc.want {
			t.Fatalf("%s transport spoke %s, want %s", tc.name, resp.Proto, tc.want)
		}
	}
}
