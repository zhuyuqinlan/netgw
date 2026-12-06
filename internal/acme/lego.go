package acme

import (
	"context"
	"crypto"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/registration"

	"netgw/internal/config"
)

// legoUser 实现 lego 的 registration.User 接口。账户私钥与注册信息
// 仅保存在内存中，不落盘。
type legoUser struct {
	email string
	key   crypto.PrivateKey
	reg   *registration.Resource
}

func (u *legoUser) GetEmail() string                        { return u.email }
func (u *legoUser) GetRegistration() *registration.Resource { return u.reg }
func (u *legoUser) GetPrivateKey() crypto.PrivateKey        { return u.key }

// legoObtainer 是 lego 的具体实现：首次需要签发时创建客户端并注册
// 一次性 ACME 账户。
type legoObtainer struct {
	client *lego.Client
}

// newLegoObtainer 在内存中生成账户私钥、注册 ACME 账户并构造客户端。
// 账户只在真正需要签发/续期时创建，因此正常运行时每个进程至多一次。
func newLegoObtainer(cfg *config.ACMEConfig, logger *slog.Logger) (obtainer, error) {
	key, err := certcrypto.GeneratePrivateKey(certcrypto.RSA2048)
	if err != nil {
		return nil, fmt.Errorf("acme: generate account key: %w", err)
	}
	user := &legoUser{email: cfg.Email, key: key}

	lcfg := lego.NewConfig(user)
	if cfg.CADir != "" {
		lcfg.CADirURL = cfg.CADir
	}
	lcfg.Certificate.KeyType = certcrypto.RSA2048

	client, err := lego.NewClient(lcfg)
	if err != nil {
		return nil, fmt.Errorf("acme: create lego client: %w", err)
	}

	provider, err := newDNSProvider(cfg)
	if err != nil {
		return nil, err
	}
	// 用配置的公共 DNS 覆盖 lego 默认从 /etc/resolv.conf 读取的递归 DNS，
	// 避免 systemd-resolved（127.0.0.53）的负缓存让传播校验误判。
	var opts []dns01.ChallengeOption
	if resolvers := normalizeResolvers(cfg.Resolvers); len(resolvers) > 0 {
		opts = append(opts, dns01.AddRecursiveNameservers(resolvers))
		logger.Info("acme: using recursive DNS resolvers", "resolvers", strings.Join(resolvers, ","))
	}
	if err := client.Challenge.SetDNS01Provider(provider, opts...); err != nil {
		return nil, fmt.Errorf("acme: set dns01 provider: %w", err)
	}

	reg, err := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
	if err != nil {
		return nil, fmt.Errorf("acme: register account for %s: %w", cfg.Email, err)
	}
	user.reg = reg
	logger.Info("acme: account registered (in-memory)", "email", cfg.Email)

	return &legoObtainer{client: client}, nil
}

// obtain 调用 lego 申请证书。lego 的 Obtain 不接受 context，因此
// 用 goroutine + select 让调用方可以超时返回；超时后该 goroutine
// 仍会跑完，但结果不再写盘。
func (o *legoObtainer) obtain(ctx context.Context, domains []string) ([]byte, []byte, error) {
	type result struct {
		res *certificate.Resource
		err error
	}
	ch := make(chan result, 1)
	go func() {
		res, err := o.client.Certificate.Obtain(certificate.ObtainRequest{
			Domains: domains,
			Bundle:  true,
		})
		ch <- result{res: res, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, nil, fmt.Errorf("acme: obtain certificate for %s: %w",
				strings.Join(domains, ","), r.err)
		}
		return r.res.Certificate, r.res.PrivateKey, nil
	}
}

// newDNSProvider 根据 dns_provider 构造 DNS-01 provider。各 provider
// 从环境变量读取凭据，这里把 credentials 中的键值（展开 ${ENV}）写入
// 进程环境后再调用对应的构造函数。
func newDNSProvider(cfg *config.ACMEConfig) (challenge.Provider, error) {
	name := strings.ToLower(strings.TrimSpace(cfg.DNSProvider))
	ctor, ok := dnsProviders[name]
	if !ok {
		return nil, fmt.Errorf("acme: unsupported dns_provider %q (supported: %s)",
			cfg.DNSProvider, strings.Join(SupportedDNSProviders(), ", "))
	}
	for k, v := range cfg.Credentials {
		if err := os.Setenv(k, expandEnv(v)); err != nil {
			return nil, fmt.Errorf("acme: set credential %s: %w", k, err)
		}
	}
	p, err := ctor()
	if err != nil {
		return nil, fmt.Errorf("acme: create %s provider: %w", name, err)
	}
	return p, nil
}

// normalizeResolvers 去除空白项，保留原顺序。
func normalizeResolvers(resolvers []string) []string {
	out := make([]string, 0, len(resolvers))
	for _, r := range resolvers {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// expandEnv 支持凭据值写成 "${ENV_NAME}" 以引用环境变量。
func expandEnv(s string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	return os.Expand(s, os.Getenv)
}
