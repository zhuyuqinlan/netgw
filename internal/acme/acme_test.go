package acme

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	legoacme "github.com/go-acme/lego/v4/acme"

	"netgw/internal/config"
)

// makeCert 生成测试用自签证书与私钥 PEM。
func makeCert(t *testing.T, notAfter time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"example.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return certPEM, keyPEM
}

type fakeObtainer struct {
	calls int
	cert  []byte
	key   []byte
	err   error
}

func (f *fakeObtainer) obtain(context.Context, []string) ([]byte, []byte, error) {
	f.calls++
	if f.err != nil {
		return nil, nil, f.err
	}
	return f.cert, f.key, nil
}

func newTestManager(t *testing.T, renewDays int) (*Manager, *fakeObtainer) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.TLS.TLSCertFile = filepath.Join(dir, "cert.pem")
	cfg.TLS.TLSKeyFile = filepath.Join(dir, "key.pem")
	cfg.TLS.ACME.Email = "test@example.com"
	cfg.TLS.ACME.RenewDays = renewDays
	cfg.TLS.ACME.Domains = []string{"example.com", "*.example.com"}
	cfg.Server.Listeners = []config.ListenerConfig{{
		Addr:    "0.0.0.0:443",
		Backend: "127.0.0.1:1",
	}}
	m, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	fake := &fakeObtainer{}
	m.newObtainer = func() (obtainer, error) { return fake, nil }
	// 测试中不真正等待退避。
	m.sleepFn = func(context.Context, time.Duration) bool { return true }
	return m, fake
}

func TestNewUsesGlobalTLSPaths(t *testing.T) {
	m, _ := newTestManager(t, 30)
	// 证书/私钥路径必须直接来自全局 tls.tls_cert/tls.tls_key。
	if filepath.Base(m.targets[0].CertPath) != "cert.pem" || filepath.Base(m.targets[0].KeyPath) != "key.pem" {
		t.Errorf("target paths = %q / %q", m.targets[0].CertPath, m.targets[0].KeyPath)
	}
}

func TestEnsureObtainsAndWrites(t *testing.T) {
	m, fake := newTestManager(t, 30)
	certPEM, keyPEM := makeCert(t, time.Now().Add(90*24*time.Hour))
	fake.cert, fake.key = certPEM, keyPEM

	if err := m.EnsureAll(context.Background()); err != nil {
		t.Fatalf("EnsureAll: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("obtain calls = %d, want 1", fake.calls)
	}

	target := m.targets[0]
	if _, err := tls.LoadX509KeyPair(target.CertPath, target.KeyPath); err != nil {
		t.Fatalf("written certificate not loadable: %v", err)
	}

	// 证书充足有效时不重复申请。
	if err := m.EnsureAll(context.Background()); err != nil {
		t.Fatalf("EnsureAll (2nd): %v", err)
	}
	if fake.calls != 1 {
		t.Errorf("obtain calls after second ensure = %d, want 1", fake.calls)
	}
}

func TestEnsureRenewsWhenNearingExpiry(t *testing.T) {
	m, fake := newTestManager(t, 30)
	// 现有证书 10 天后过期，落在 30 天续期窗口内。
	oldCert, oldKey := makeCert(t, time.Now().Add(10*24*time.Hour))
	target := m.targets[0]
	if err := writeFile(target.CertPath, oldCert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(target.KeyPath, oldKey, 0o600); err != nil {
		t.Fatal(err)
	}

	newCert, newKey := makeCert(t, time.Now().Add(90*24*time.Hour))
	fake.cert, fake.key = newCert, newKey
	if err := m.EnsureAll(context.Background()); err != nil {
		t.Fatalf("EnsureAll: %v", err)
	}
	if fake.calls != 1 {
		t.Errorf("obtain calls = %d, want 1", fake.calls)
	}
	got, err := loadCertificate(target.CertPath, target.KeyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !got.NotAfter.Equal(mustParseCert(t, newCert).NotAfter) {
		t.Error("certificate file was not replaced with renewed one")
	}
}

func TestEnsureKeepsUsableCertOnRenewFailure(t *testing.T) {
	m, fake := newTestManager(t, 30)
	oldCert, oldKey := makeCert(t, time.Now().Add(10*24*time.Hour))
	target := m.targets[0]
	if err := writeFile(target.CertPath, oldCert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(target.KeyPath, oldKey, 0o600); err != nil {
		t.Fatal(err)
	}
	fake.err = errors.New("dns propagation failed")

	if err := m.EnsureAll(context.Background()); err != nil {
		t.Fatalf("EnsureAll should tolerate renewal failure while cert is still valid: %v", err)
	}
	// 旧证书文件保持不变。
	got, err := os.ReadFile(target.CertPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(oldCert) {
		t.Error("certificate file changed after failed renewal")
	}
}

func TestEnsureFailsWithoutUsableCert(t *testing.T) {
	m, fake := newTestManager(t, 30)
	fake.err = errors.New("acme unavailable")
	if err := m.EnsureAll(context.Background()); err == nil {
		t.Fatal("EnsureAll should fail when no usable certificate exists")
	}
}

func mustParseCert(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("pem decode failed")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestEnsureReobtainsOnCertKeyMismatch(t *testing.T) {
	m, fake := newTestManager(t, 30)
	target := m.targets[0]
	certPEM, _ := makeCert(t, time.Now().Add(90*24*time.Hour))
	_, otherKey := makeCert(t, time.Now().Add(90*24*time.Hour))
	if err := writeFile(target.CertPath, certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(target.KeyPath, otherKey, 0o600); err != nil {
		t.Fatal(err)
	}

	newCert, newKey := makeCert(t, time.Now().Add(90*24*time.Hour))
	fake.cert, fake.key = newCert, newKey
	if err := m.EnsureAll(context.Background()); err != nil {
		t.Fatalf("EnsureAll: %v", err)
	}
	if fake.calls != 1 {
		t.Errorf("obtain calls = %d, want 1", fake.calls)
	}
	if _, err := tls.LoadX509KeyPair(target.CertPath, target.KeyPath); err != nil {
		t.Errorf("certificate/key still mismatched: %v", err)
	}
}

func TestNewDNSProviderUnsupported(t *testing.T) {
	_, err := newDNSProvider(&config.ACMEConfig{DNSProvider: "no-such-provider"})
	if err == nil {
		t.Fatal("unsupported dns_provider should return an error")
	}
	if !strings.Contains(err.Error(), "supported:") {
		t.Errorf("error should list supported providers: %v", err)
	}
}

// retryObtainer 前 failures 次失败，之后返回测试证书。
type retryObtainer struct {
	failures int
	calls    int
	cert     []byte
	key      []byte
	err      error
}

func (r *retryObtainer) obtain(context.Context, []string) ([]byte, []byte, error) {
	r.calls++
	if r.calls <= r.failures {
		return nil, nil, r.err
	}
	return r.cert, r.key, nil
}

func TestObtainRetriesTransientFailures(t *testing.T) {
	m, _ := newTestManager(t, 30)
	m.cfg.Retries = 2
	certPEM, keyPEM := makeCert(t, time.Now().Add(90*24*time.Hour))
	o := &retryObtainer{failures: 1, cert: certPEM, key: keyPEM, err: errors.New("dns propagation timeout")}
	m.newObtainer = func() (obtainer, error) { return o, nil }

	if err := m.EnsureAll(context.Background()); err != nil {
		t.Fatalf("EnsureAll: %v", err)
	}
	if o.calls != 2 {
		t.Errorf("obtain calls = %d, want 2", o.calls)
	}
}

func TestObtainStopsAfterMaxRetries(t *testing.T) {
	m, _ := newTestManager(t, 30)
	m.cfg.Retries = 2
	o := &retryObtainer{failures: 10, err: errors.New("dns propagation timeout")}
	m.newObtainer = func() (obtainer, error) { return o, nil }

	if err := m.EnsureAll(context.Background()); err == nil {
		t.Fatal("EnsureAll should fail after exhausting retries")
	}
	if o.calls != 3 {
		t.Errorf("obtain calls = %d, want 3", o.calls)
	}
}

func TestObtainDoesNotRetryACMEProblem(t *testing.T) {
	m, _ := newTestManager(t, 30)
	m.cfg.Retries = 3
	o := &retryObtainer{failures: 10, err: &legoacme.ProblemDetails{
		HTTPStatus: 403,
		Type:       "urn:ietf:params:acme:error:unauthorized",
	}}
	m.newObtainer = func() (obtainer, error) { return o, nil }

	if err := m.EnsureAll(context.Background()); err == nil {
		t.Fatal("EnsureAll should fail on non-retryable ACME problem")
	}
	if o.calls != 1 {
		t.Errorf("obtain calls = %d, want 1 (no retry on ACME problem)", o.calls)
	}
}

func TestRetryDelayBounds(t *testing.T) {
	if got := retryDelay(1); got != retryBaseDelay {
		t.Errorf("retryDelay(1) = %v", got)
	}
	if got := retryDelay(100); got != retryMaxDelay {
		t.Errorf("retryDelay(100) = %v, want cap %v", got, retryMaxDelay)
	}
}

func TestNormalizeResolvers(t *testing.T) {
	got := normalizeResolvers([]string{" 223.5.5.5 ", "", "8.8.8.8"})
	want := []string{"223.5.5.5", "8.8.8.8"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("normalizeResolvers = %v, want %v", got, want)
	}
}

func TestSupportedDNSProviders(t *testing.T) {
	got := SupportedDNSProviders()
	for _, want := range []string{"alidns", "cloudflare", "dnspod"} {
		found := false
		for _, name := range got {
			if name == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("provider %q missing from %v", want, got)
		}
	}
}
