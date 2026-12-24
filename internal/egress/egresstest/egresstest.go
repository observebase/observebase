package egresstest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/egress"
)

func NewClient(t testing.TB, allow egress.Allowlist, handler http.Handler, hosts ...string) *egress.Client {
	t.Helper()
	return NewLimitedClient(t, allow, egress.PrivateTargets{}, handler, hosts...)
}

func NewLimitedClient(t testing.TB, allow egress.Allowlist, private egress.PrivateTargets, handler http.Handler, hosts ...string) *egress.Client {
	t.Helper()
	address, pool := serve(t, handler, hosts)
	return egress.NewDialingTo(allow, egress.Options{UserAgent: "TestAgent/1", Private: private}, address, pool)
}

const publicAddress = "8.8.8.8:443"

func NewPublicClient(t testing.TB, allow egress.Allowlist, handler http.Handler, hosts ...string) *egress.Client {
	t.Helper()
	address, pool := serve(t, handler, hosts)
	proxy := ServeProxy(t, address, nil).Parse(t, "", "")
	return egress.NewDialingTo(allow, egress.Options{UserAgent: "TestAgent/1", Proxy: proxy}, publicAddress, pool)
}

func serve(t testing.TB, handler http.Handler, hosts []string) (address string, pool *x509.CertPool) {
	t.Helper()
	cert, pool := certificate(t, hosts)
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server.Listener.Addr().String(), pool
}

func certificate(t testing.TB, hosts []string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "egresstest"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              hosts,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}
