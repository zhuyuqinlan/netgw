// Package acme 基于 lego 实现 ACME（Let's Encrypt）证书的自动申请
// 与续期。
//
// 证书直接写入全局 tls.tls_cert / tls.tls_key 路径；gateway 的证书
// 热重载会在下一次 TLS 握手时按文件状态自动加载新证书，因此续期后
// 无需重启或显式通知。账户密钥与注册信息仅保存在内存中，不产生任何
// 中间文件。
package acme

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-acme/lego/v4/acme"

	"netgw/internal/config"
)

// renewCheckInterval 是后台续期检查周期。证书剩余有效期小于
// acme.renew_days 时才真正续期，因此该周期只影响检查频率。
const renewCheckInterval = 12 * time.Hour

// obtainTimeout 限制单次证书申请/续期的整体耗时（含 DNS 传播等待与重试）。
const obtainTimeout = 10 * time.Minute

// 重试退避：第 n 次重试等待 retryBaseDelay<<(n-1)，上限 retryMaxDelay。
const (
	retryBaseDelay = 10 * time.Second
	retryMaxDelay  = 2 * time.Minute
)

// Target 是一份由 ACME 托管的证书目标（全局 tls 证书）。
type Target struct {
	// Addr 是使用该证书的监听地址（仅用于日志与查找）。
	Addr string
	// Domains 是证书覆盖的域名列表，首个为 CommonName。
	Domains []string
	// CertPath / KeyPath 直接取自全局 tls.tls_cert / tls.tls_key。
	CertPath string
	KeyPath  string
}

// obtainer 抽象证书申请动作，便于单元测试注入假实现。
type obtainer interface {
	obtain(ctx context.Context, domains []string) (certPEM, keyPEM []byte, err error)
}

// Manager 管理全部 ACME 证书目标：启动时确保证书可用，运行期间
// 周期性检查并续期。
type Manager struct {
	cfg     *config.ACMEConfig
	logger  *slog.Logger
	targets []Target

	mu          sync.Mutex
	obt         obtainer
	newObtainer func() (obtainer, error)
	// sleepFn 用于重试退避，可注入以便测试不真正等待。
	sleepFn func(ctx context.Context, d time.Duration) bool

	started  atomic.Bool
	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
}

// New 根据配置构造 Manager。证书输出路径即全局 tls.tls_cert/tls_key，
// 不额外产生目录或账户文件。
func New(cfg *config.Config, logger *slog.Logger) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		cfg:     &cfg.TLS.ACME,
		logger:  logger,
		sleepFn: sleepCtx,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	m.newObtainer = func() (obtainer, error) { return newLegoObtainer(m.cfg, m.logger) }

	a := cfg.TLS.ACME
	if len(a.Domains) == 0 {
		return m, nil
	}
	if !cfg.TLS.Enabled() {
		return nil, fmt.Errorf("acme: tls.tls_cert and tls.tls_key are required")
	}
	m.targets = []Target{{
		Addr:     "tls",
		Domains:  append([]string(nil), a.Domains...),
		CertPath: cfg.TLS.TLSCertFile,
		KeyPath:  cfg.TLS.TLSKeyFile,
	}}
	return m, nil
}

// EnsureAll 检查全部证书：缺失或即将过期时申请/续期。首次启动且
// 无可用证书时返回错误（证书问题必须在启动期暴露）；已有可用证书
// 但续期失败时仅告警，保留旧证书等待下一轮重试。
func (m *Manager) EnsureAll(ctx context.Context) error {
	var firstErr error
	for _, t := range m.targets {
		if err := m.ensure(ctx, t); err != nil {
			if cert, cErr := loadCertificate(t.CertPath, t.KeyPath); cErr == nil && time.Now().Before(cert.NotAfter) {
				m.logger.Warn("acme: renewal failed, keeping current certificate",
					"addr", t.Addr, "cert", t.CertPath, "error", err)
				continue
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("acme: %s: %w", t.Addr, err)
			}
		}
	}
	return firstErr
}

// Start 启动后台续期检查循环（幂等）。
func (m *Manager) Start() {
	if !m.started.CompareAndSwap(false, true) {
		return
	}
	go m.loop()
}

// Stop 停止后台续期检查并等待其退出（幂等）。
func (m *Manager) Stop() {
	m.stopOnce.Do(func() { close(m.stop) })
	if m.started.Load() {
		select {
		case <-m.done:
		case <-time.After(5 * time.Second):
		}
	}
}

func (m *Manager) loop() {
	defer close(m.done)
	if len(m.targets) == 0 {
		return
	}
	ticker := time.NewTicker(renewCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), obtainTimeout)
			if err := m.EnsureAll(ctx); err != nil {
				m.logger.Error("acme: periodic renewal failed", "error", err)
			}
			cancel()
		}
	}
}

// ensure 对单个目标做"缺失/临期则申请"的判断。证书与私钥必须能成对
// 加载，否则视为不可用并重新申请（避免写盘中断造成永久不匹配）。
func (m *Manager) ensure(ctx context.Context, t Target) error {
	cert, err := loadCertificate(t.CertPath, t.KeyPath)
	if err != nil {
		if !os.IsNotExist(err) {
			m.logger.Warn("acme: existing certificate unusable, re-obtaining",
				"addr", t.Addr, "cert", t.CertPath, "error", err)
		}
		return m.obtain(ctx, t)
	}
	if time.Until(cert.NotAfter) > time.Duration(m.cfg.RenewDays)*24*time.Hour {
		return nil
	}
	m.logger.Info("acme: certificate nearing expiry, renewing",
		"addr", t.Addr, "cert", t.CertPath,
		"not_after", cert.NotAfter, "renew_days", m.cfg.RenewDays)
	return m.obtain(ctx, t)
}

// obtain 申请证书并直接写入 tls.tls_cert / tls.tls_key。
func (m *Manager) obtain(ctx context.Context, t Target) error {
	o, err := m.getObtainer()
	if err != nil {
		return err
	}
	m.logger.Info("acme: obtaining certificate",
		"addr", t.Addr, "domains", strings.Join(t.Domains, ","))
	certPEM, keyPEM, err := m.obtainWithRetry(ctx, o, t.Domains)
	if err != nil {
		return err
	}
	// 不写临时文件：先写证书再写私钥，最后成对校验。若写入中途失败
	// 导致不匹配，下一轮确保/续期会检测到并重新申请；热重载在加载失败
	// 时沿用旧证书，不会把不匹配的密钥对外提供。
	if err := writeFile(t.CertPath, certPEM, 0o644); err != nil {
		return fmt.Errorf("write certificate: %w", err)
	}
	if err := writeFile(t.KeyPath, keyPEM, 0o600); err != nil {
		return fmt.Errorf("write private key: %w", err)
	}
	if _, err := loadCertificate(t.CertPath, t.KeyPath); err != nil {
		return fmt.Errorf("verify written certificate: %w", err)
	}
	m.logger.Info("acme: certificate updated",
		"addr", t.Addr, "cert", t.CertPath, "key", t.KeyPath,
		"domains", strings.Join(t.Domains, ","))
	return nil
}

// obtainWithRetry 在可重试错误上按指数退避重试，最多 cfg.Retries 次。
func (m *Manager) obtainWithRetry(ctx context.Context, o obtainer, domains []string) ([]byte, []byte, error) {
	attempts := m.cfg.Retries + 1
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			if !m.sleepFn(ctx, retryDelay(attempt-1)) {
				return nil, nil, ctx.Err()
			}
		}
		certPEM, keyPEM, err := o.obtain(ctx, domains)
		if err == nil {
			return certPEM, keyPEM, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, nil, err
		}
		if !isRetryable(err) {
			return nil, nil, err
		}
		if attempt < attempts {
			m.logger.Warn("acme: obtain failed, retrying",
				"attempt", attempt, "max_attempts", attempts,
				"delay", retryDelay(attempt).String(), "error", err)
		}
	}
	return nil, nil, fmt.Errorf("acme: obtain failed after %d attempt(s): %w", attempts, lastErr)
}

// retryDelay 返回第 n 次重试（1 起）前的等待时间。
func retryDelay(n int) time.Duration {
	if n < 1 {
		n = 1
	}
	d := retryBaseDelay << (n - 1)
	if d <= 0 || d > retryMaxDelay {
		return retryMaxDelay
	}
	return d
}

// isRetryable 判断错误是否值得重试：网络/DNS 传播等普通错误可重试；
// ACME 协议错误仅在服务端 5xx 时重试，避免触发速率限制。
func isRetryable(err error) bool {
	var nonceErr *acme.NonceError
	if errors.As(err, &nonceErr) {
		return true
	}
	var problem *acme.ProblemDetails
	if errors.As(err, &problem) {
		return problem.HTTPStatus >= 500
	}
	return true
}

// sleepCtx 等待 d，期间 ctx 取消则返回 false。
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (m *Manager) getObtainer() (obtainer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.obt != nil {
		return m.obt, nil
	}
	o, err := m.newObtainer()
	if err != nil {
		return nil, err
	}
	m.obt = o
	return o, nil
}

// loadCertificate 校验证书与私钥成对可用，并返回证书（leaf）。
func loadCertificate(certPath, keyPath string) (*x509.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	return leaf, nil
}

// writeFile 直接写入目标文件（不做临时文件 + rename）。私钥写入后
// 显式 chmod，保证替换已有文件时权限仍为 0600。
func writeFile(path string, data []byte, perm os.FileMode) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}
