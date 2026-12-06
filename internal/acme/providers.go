package acme

import (
	"sort"

	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/providers/dns/alidns"
	"github.com/go-acme/lego/v4/providers/dns/cloudflare"
	"github.com/go-acme/lego/v4/providers/dns/digitalocean"
	"github.com/go-acme/lego/v4/providers/dns/dnspod"
	"github.com/go-acme/lego/v4/providers/dns/duckdns"
	"github.com/go-acme/lego/v4/providers/dns/gandi"
	"github.com/go-acme/lego/v4/providers/dns/hetzner"
	"github.com/go-acme/lego/v4/providers/dns/linode"
	"github.com/go-acme/lego/v4/providers/dns/namecheap"
	"github.com/go-acme/lego/v4/providers/dns/vultr"
)

// dnsProviders 是编译内置的 DNS-01 provider 集合。键名与 lego 的
// `--dns` 参数一致；新增 provider 只需在此注册（会引入其依赖）。
//
// 各 provider 均通过环境变量读取凭据，因此 tls.acme.credentials 的
// 键名就是对应环境变量名，例如：
//
//	alidns       ALICLOUD_ACCESS_KEY / ALICLOUD_SECRET_KEY
//	cloudflare   CF_DNS_API_TOKEN（或 CF_API_EMAIL + CF_API_KEY）
//	dnspod       DNSPOD_API_KEY
//	digitalocean DO_AUTH_TOKEN
//	duckdns      DUCKDNS_TOKEN
//	namecheap    NAMECHEAP_API_USER / NAMECHEAP_API_KEY
//	hetzner      HETZNER_API_KEY
//	gandi        GANDI_API_KEY
//	vultr        VULTR_API_KEY
//	linode       LINODE_TOKEN
var dnsProviders = map[string]func() (challenge.Provider, error){
	"alidns":       func() (challenge.Provider, error) { return alidns.NewDNSProvider() },
	"cloudflare":   func() (challenge.Provider, error) { return cloudflare.NewDNSProvider() },
	"dnspod":       func() (challenge.Provider, error) { return dnspod.NewDNSProvider() },
	"digitalocean": func() (challenge.Provider, error) { return digitalocean.NewDNSProvider() },
	"duckdns":      func() (challenge.Provider, error) { return duckdns.NewDNSProvider() },
	"namecheap":    func() (challenge.Provider, error) { return namecheap.NewDNSProvider() },
	"hetzner":      func() (challenge.Provider, error) { return hetzner.NewDNSProvider() },
	"gandi":        func() (challenge.Provider, error) { return gandi.NewDNSProvider() },
	"vultr":        func() (challenge.Provider, error) { return vultr.NewDNSProvider() },
	"linode":       func() (challenge.Provider, error) { return linode.NewDNSProvider() },
}

// SupportedDNSProviders 返回当前编译支持的 provider 名称（已排序）。
func SupportedDNSProviders() []string {
	names := make([]string, 0, len(dnsProviders))
	for name := range dnsProviders {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
