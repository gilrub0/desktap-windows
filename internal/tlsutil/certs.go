package tlsutil

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"desktap/internal/netinfo"
)

// Bundle holds DeskTap's TLS configuration and the downloadable local Root CA PEM.
type Bundle struct {
	TLSConfig *tls.Config
	CACertPEM []byte
	CertDir   string
}

// LoadOrCreate loads or generates a persistent local Root CA and a LAN-IP SAN leaf certificate
// in certDir so mobile browsers can connect over HTTPS (required for microphone getUserMedia).
func LoadOrCreate(certDir string) (*Bundle, error) {
	if err := os.MkdirAll(certDir, 0o700); err != nil {
		return nil, fmt.Errorf("create cert dir: %w", err)
	}

	caCertPath := filepath.Join(certDir, "ca.crt")
	caKeyPath := filepath.Join(certDir, "ca.key")
	srvCertPath := filepath.Join(certDir, "server.crt")
	srvKeyPath := filepath.Join(certDir, "server.key")

	caCert, caKey, caPEM, err := loadOrCreateCA(caCertPath, caKeyPath)
	if err != nil {
		return nil, err
	}

	wantedIPs, wantedDNS := collectSANs()
	tlsCert, err := loadOrCreateLeaf(srvCertPath, srvKeyPath, caCert, caKey, wantedIPs, wantedDNS)
	if err != nil {
		return nil, err
	}

	return &Bundle{
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{tlsCert},
		},
		CACertPEM: caPEM,
		CertDir:   certDir,
	}, nil
}

func collectSANs() ([]net.IP, []string) {
	ips := []net.IP{
		net.ParseIP("127.0.0.1"),
		net.ParseIP("::1"),
	}
	seen := map[string]bool{"127.0.0.1": true, "::1": true}
	for _, a := range netinfo.ListLANIPv4() {
		if ip := net.ParseIP(a.IP); ip != nil && !seen[a.IP] {
			seen[a.IP] = true
			ips = append(ips, ip)
		}
	}

	dns := []string{"localhost"}
	if host, err := os.Hostname(); err == nil && host != "" {
		clean := strings.TrimSpace(host)
		dns = append(dns, clean, clean+".local")
	}
	return ips, dns
}

func loadOrCreateCA(certPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	certPEM, err1 := os.ReadFile(certPath)
	keyPEM, err2 := os.ReadFile(keyPath)
	if err1 == nil && err2 == nil {
		if cert, key, err := parseCertAndKey(certPEM, keyPEM); err == nil {
			if time.Now().Add(30 * 24 * time.Hour).Before(cert.NotAfter) {
				return cert, key, certPEM, nil
			}
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("generate CA key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "DeskTap Local Root CA",
			Organization: []string{"DeskTap"},
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create CA cert: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})

	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return nil, nil, nil, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return nil, nil, nil, err
	}
	return cert, key, certPEM, nil
}

func loadOrCreateLeaf(certPath, keyPath string, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, ips []net.IP, dns []string) (tls.Certificate, error) {
	certPEM, err1 := os.ReadFile(certPath)
	keyPEM, err2 := os.ReadFile(keyPath)
	if err1 == nil && err2 == nil {
		if cert, _, err := parseCertAndKey(certPEM, keyPEM); err == nil {
			if leafValidFor(cert, caCert, ips) {
				if pair, err := tls.X509KeyPair(certPEM, keyPEM); err == nil {
					return pair, nil
				}
			}
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate leaf key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "DeskTap LAN Host",
			Organization: []string{"DeskTap"},
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(820 * 24 * time.Hour), // Within Apple 825-day TLS limit
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           ips,
		DNSNames:              dns,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create leaf cert: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})

	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

func leafValidFor(leaf, ca *x509.Certificate, wantedIPs []net.IP) bool {
	if time.Now().Add(30 * 24 * time.Hour).After(leaf.NotAfter) {
		return false
	}
	if err := leaf.CheckSignatureFrom(ca); err != nil {
		return false
	}
	have := make(map[string]bool, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		have[ip.String()] = true
	}
	for _, ip := range wantedIPs {
		if !have[ip.String()] {
			return false
		}
	}
	return true
}

func parseCertAndKey(certPEM, keyPEM []byte) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, _ := pem.Decode(certPEM)
	if cb == nil {
		return nil, nil, fmt.Errorf("invalid cert PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil {
		return nil, nil, fmt.Errorf("invalid key PEM")
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	return rand.Int(rand.Reader, limit)
}

// WrapHTTPSWithRedirect wraps a TCP listener so TLS connections are served over HTTPS,
// while accidental plain-HTTP requests on the same port receive a 301 redirect to https://.
func WrapHTTPSWithRedirect(inner net.Listener, tlsCfg *tls.Config) net.Listener {
	return &redirectListener{
		Listener: inner,
		tlsCfg:   tlsCfg,
	}
}

type redirectListener struct {
	net.Listener
	tlsCfg *tls.Config
}

func (l *redirectListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		br := bufio.NewReaderSize(conn, 1024)
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		peek, err := br.Peek(1)
		_ = conn.SetReadDeadline(time.Time{})
		if err != nil {
			_ = conn.Close()
			continue
		}
		// 0x16 is TLS Handshake record (ClientHello)
		if peek[0] == 0x16 {
			return tls.Server(&bufferedConn{Conn: conn, br: br}, l.tlsCfg), nil
		}
		// Plain HTTP hit on the HTTPS port -> redirect cleanly to https://
		go handlePlainHTTPRedirect(conn, br)
	}
}

type bufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.br.Read(p)
}

func handlePlainHTTPRedirect(conn net.Conn, br *bufio.Reader) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	host := req.Host
	if host == "" {
		host = conn.LocalAddr().String()
	}
	target := "https://" + host + req.URL.RequestURI()
	resp := fmt.Sprintf("HTTP/1.1 301 Moved Permanently\r\nLocation: %s\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", target)
	_, _ = conn.Write([]byte(resp))
}
