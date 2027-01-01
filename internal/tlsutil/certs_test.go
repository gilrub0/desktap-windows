package tlsutil

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"testing"
)

func TestLoadOrCreateAndHTTPRedirect(t *testing.T) {
	dir := t.TempDir()
	b1, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("LoadOrCreate 1 failed: %v", err)
	}
	if len(b1.CACertPEM) == 0 {
		t.Fatalf("expected non-empty CA PEM")
	}

	// Second load reuses existing CA & cert cleanly
	b2, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("LoadOrCreate 2 failed: %v", err)
	}
	if string(b1.CACertPEM) != string(b2.CACertPEM) {
		t.Fatalf("expected persistent Root CA across loads")
	}

	// Verify HTTPS server works with our Root CA AND plain HTTP redirects to HTTPS on the same port
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ln := WrapHTTPSWithRedirect(rawLn, b1.TLSConfig)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}),
	}
	go srv.Serve(ln)
	defer srv.Close()

	addr := rawLn.Addr().String()

	// 1. HTTPS request verified against our generated Root CA
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b1.CACertPEM) {
		t.Fatalf("failed to parse CA PEM")
	}
	httpsClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
	}
	resp, err := httpsClient.Get("https://" + addr + "/hello")
	if err != nil {
		t.Fatalf("HTTPS GET failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTPS status = %d, want 200", resp.StatusCode)
	}

	// 2. Plain HTTP request on the same port gets 301 redirect to https://
	noRedirectClient := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp2, err := noRedirectClient.Get("http://" + addr + "/hello")
	if err != nil {
		t.Fatalf("HTTP GET redirect test failed: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusMovedPermanently {
		t.Fatalf("HTTP status = %d, want 301", resp2.StatusCode)
	}
	wantLoc := "https://" + addr + "/hello"
	if got := resp2.Header.Get("Location"); got != wantLoc {
		t.Fatalf("Location = %q, want %q", got, wantLoc)
	}
}
