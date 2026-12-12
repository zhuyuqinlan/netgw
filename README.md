# netgw

轻量级、高性能、可独立部署的 **Go 多端口 HTTP(S) 反向代理网关**，单二进制即可运行；仅 ACME 自动证书功能引入 [lego](https://github.com/go-acme/lego) 依赖。

配置 `listeners` 列表监听任意多个端口，每个端口独立配置 backend、路由与静态站点；顶层 `tls` 统一配置证书。HTTP 请求按处理链走：`/hello` 欢迎页 → 前缀路由反代 → 静态文件 → backend 兜底；非 HTTP 连接（如 Minecraft）按原始 TCP 透传。配置 TLS 证书后同一端口同时服务 HTTPS 与原始 TCP——按连接首字节嗅探，TLS 在网关终止。

## 特性

- **多端口**：`listeners` 列表，每端口独立的 backend、路由与静态站点。
- **前缀路由**：最长前缀优先，可选剥掉前缀，路由级 `web_root` 静态站点。
- **静态站点**：端口级/路由级 `web_root`（类似 nginx root），index.html 为目录索引，文件不存在回退反代。
- **内置欢迎页**：任意端口访问 `/hello` 返回状态页（用户 `/hello` 路由可覆盖）。
- **完整代理语义**：基于 `httputil.ReverseProxy`，支持 Keep-Alive、流式请求/响应、WebSocket、大文件上传，后端不可用返回 502。
- **HTTPS + TCP 混合端口**：TLS 按连接嗅探，非 TLS 协议零影响，全局证书热重载。
- **自动证书**：内置 ACME（lego）DNS-01 申请与续期，凭据可放配置或环境变量，续期后热加载。
- **优雅退出**：SIGINT/SIGTERM 后停止接收新连接并排空活跃请求。

## 快速开始

环境要求：Go 1.23+。

```bash
make run                        # 自动生成 config.local.yaml 并启动
./netgw -config config.yaml     # 或显式指定配置
```

## 下载与安装

推送到 `v*` Tag 会自动构建并发布 GitHub Release：

| 文件 | 平台 |
|---|---|
| `netgw-<版本>-windows-{amd64,arm64}.zip` | Windows |
| `netgw-<版本>-linux-{amd64,arm64}.zip` | Linux 便携包 |
| `netgw-<版本>-linux-{amd64,arm64}.deb` | Debian/Ubuntu |
| `netgw-<版本>-linux-{amd64,arm64}.rpm` | RHEL/Fedora/SUSE |
| `netgw-<版本>-darwin-{amd64,arm64}.zip` | macOS |

产物文件名、包元数据与 `netgw -version` 输出中的版本号一致。Linux 的 deb/rpm
均使用发布密钥做过 GPG 签名，Release 同时附带 `SHA256SUMS` 校验和与
`netgw-signing-key.asc` 公钥。

### 校验发行包

```bash
# 1. 校验 SHA-256（在下载目录执行；缺少的文件会被忽略）
sha256sum -c SHA256SUMS --ignore-missing

# 2. 导入发布公钥
gpg --import netgw-signing-key.asc

# 3. 校验 RPM 签名（需要 rpm；已导入公钥即可）
rpm --checksig netgw-<版本>-linux-amd64.rpm

# 4. 校验 DEB 签名（发布包附带脚本，仅依赖 gpg 与 binutils 的 ar）
chmod +x netgw-verify-deb-signature.sh
./netgw-verify-deb-signature.sh netgw-<版本>-linux-amd64.deb
```

`dpkg -i` / `rpm -U` 在未导入公钥时会提示签名未知，导入上面公钥后不再提示。

### ZIP 便携式运行

解压即用，不注册服务、不写入系统目录：

```bash
unzip netgw-<版本>-linux-amd64.zip
cd netgw
./netgw                        # 使用同目录 config.yaml
./netgw -config /path/to.yaml  # 或显式指定
```

macOS 首次运行若被 Gatekeeper 拦截，可执行 `xattr -d com.apple.quarantine netgw`。

### DEB / RPM 安装

```bash
sudo dpkg -i netgw-<版本>-linux-amd64.deb   # Debian / Ubuntu
sudo rpm -i netgw-<版本>-linux-amd64.rpm    # RHEL / Fedora / SUSE
```

安装布局：

```text
/usr/sbin/netgw                       可执行文件
/etc/netgw/config.yaml                系统级配置（升级不覆盖）
/usr/share/doc/netgw/                 文档与 MIT 协议
/usr/lib/systemd/system/netgw.service systemd 服务单元
```

- 仅 DEB/RPM 注册 systemd 服务，不创建 `/usr/bin` 软链接。
- 程序以专用非 root 用户 `netgw` 运行。
- 二进制安装在 `/usr/sbin/netgw`（SELinux 标签 `bin_t`）。**不要**放到
  `/usr/lib`：该目录是 `lib_t`，systemd 启动后会停留在 `init_t` 域，
  SELinux 会拒绝 `name_connect`/`name_bind`（如连接后端 8080）。
- 安装后自动 enable（不自动 start），启动前按需修改 `/etc/netgw/config.yaml`。
- 安装包自带通用模板（监听 `0.0.0.0:7822`、无 TLS）；升级时已有配置不被覆盖。
  手动证书请放在服务账号可读的位置（如 `/etc/netgw/`，`chown root:netgw`、
  `chmod 640`），并在配置中使用**绝对路径**：服务以 `netgw` 用户运行且启用
  `ProtectHome=true`，不要指向 `/root` 或用户家目录。
  使用 ACME 自动证书时，`tls.tls_cert`/`tls.tls_key` 需由 `netgw` 用户可写，
  推荐指向 `/var/lib/netgw/`（由 `StateDirectory=netgw` 创建）。

```bash
sudo systemctl start netgw
sudo systemctl enable netgw
journalctl -u netgw -f
```

### 升级与卸载

```bash
# ZIP：直接替换可执行文件，配置不受影响
sudo dpkg -i netgw-<版本>-linux-amd64.deb   # DEB 升级
sudo apt purge netgw                       # DEB 彻底清除（含配置）
sudo rpm -U netgw-<版本>-linux-amd64.rpm    # RPM 升级
sudo rpm -e netgw                    # RPM 卸载（保留配置）
```

> **从 1.1.0 升级**：1.1.0 的 RPM `%preun` 里是未展开的 systemd 宏原文，
> 升级时会报 `fg: 无任务控制` 并中止（此时执行的仍是旧包脚本，新包无法修复）。
> 改用跳过脚本的方式升级，再手动启用服务：
>
> ```bash
> sudo rpm -Uvh --noscripts netgw-<版本>-linux-amd64.rpm
> sudo systemctl daemon-reload && sudo systemctl enable --now netgw
> ```
>
> 1.1.1 及之后的版本已修复，后续升级不需要 `--noscripts`。

## 配置

`config.yaml`（所有字段均有默认值）：

```yaml
# 全局默认请求头读取期限（listener 未单独配置时生效）。
read_header_timeout: 10s
# 监听端口列表，每个端口独立配置 backend、路由与静态站点。
# 访问 http://<addr>/hello 返回内置欢迎页（用户 /hello 路由可覆盖）。
listeners:
  - addr: "0.0.0.0:7822"     # 监听地址（必填）
    backend: "127.0.0.1:8080"  # 未命中路由时整条连接透传到这里（必填）
    routes:                  # 可选：HTTP 路径前缀路由（WebSocket 同样透传）
      "/api": "127.0.0.1:9091"   # 简写：前缀保留
      "/files":                  # 完整写法：可剥前缀
        backend: "127.0.0.1:9092"
        strip_prefix: true       # /files/x → 后端收到 /x
        # web_root: "/var/www/files"  # 可选：路由级静态站点——命中该
        #                             # 前缀且文件存在时伺服静态文件，
        #                             # 文件不存在时反代到该路由 backend
    web_root: "/var/www/mysite"  # 可选：端口级静态站点目录（类似 nginx root），
                                 # 未命中路由的请求伺服静态文件，
                                 # 文件不存在时反代到 backend

# 全局 TLS / 自动证书（ACME）。配置后所有端口启用 HTTPS 并共用同一份
# 证书。证书直接写入 tls.tls_cert/tls.tls_key；账户信息只保存在内存中。
# 配置 acme.domains 后自动申请/续期。
# tls:
#   tls_cert: "/var/lib/netgw/cert.pem"   # 必须成对
#   tls_key: "/var/lib/netgw/key.pem"
#   acme:
#     domains:
#       - "example.com"
#       - "*.example.com"
#     email: "you@example.com"
#     dns_provider: "alidns"              # 选填，默认 alidns
#     renew_days: 30                      # 选填，剩余有效期小于此值即续期
#     credentials:                        # 键名 = provider 的环境变量名
#       ALICLOUD_ACCESS_KEY: "your-access-key"   # 也支持 "${ALICLOUD_ACCESS_KEY}"
#       ALICLOUD_SECRET_KEY: "your-secret-key"

http:
  connect_timeout: 5s          # 连接后端超时
  tls_skip_verify: false       # HTTPS 后端使用自签证书时设为 true（仅测试）

logging:
  level: "info"                # debug / info / warn / error
```

### 配置加载优先级

1. 命令行 `-config` 指定的文件（必须存在）。
2. 用户级配置：Windows `%APPDATA%/netgw/config.yaml`；Linux/macOS `~/.config/netgw/config.yaml`。
3. 系统级配置：`/etc/netgw/config.yaml`（Windows 无）。
4. 工作目录下的 `config.yaml`。
5. 内置默认值。

配置文件存在但解析失败时直接报错退出。`netgw -install-config` 可生成用户级默认配置，已存在则不覆盖。

### 路由规则

HTTP 请求处理链（最长前缀优先）：

1. `/hello`：内置欢迎页（用户配置 `/hello` 路由则被路由覆盖）。
2. 命中 `routes` 前缀：该路由 `web_root` 下文件存在 → 伺服静态文件；否则反代到该路由 `backend`。
3. 未命中路由：端口 `web_root` 下文件存在 → 伺服静态文件。
4. 以上都不满足：反代到端口 `backend`。

非 HTTP 连接（首字节嗅探非 HTTP 方法）整条原始透传到端口 `backend`。

其他规则：

- **最长前缀优先**：`/api` 与 `/api/v1` 并存时，`/api/v1/x` 命中后者；`/apiweb` 会命中 `/api`（纯字符串前缀）。
- **strip_prefix**：只重写路径（`/api/users` → `/users`），查询串保留；剥完为空则转发为 `/`；对静态路径同样生效。
- **backend 必填**：每个 listener 与每条 route 都必须有 `backend`，它是最后的兜底。
- **转发头**：自动设置 `X-Forwarded-For` 与 `X-Forwarded-Proto`。
- **安全**：转发目标只来自配置文件，客户端无法指定，不存在开放代理风险。

### HTTPS 混合端口

顶层 `tls` 段同时配置 `tls_cert` 与 `tls_key`（PEM）即全局启用 HTTPS，所有端口共用同一份证书：

```yaml
tls:
  tls_cert: "/etc/netgw/cert.pem"
  tls_key: "/etc/netgw/key.pem"
```

首字节是 TLS handshake record（`0x16 0x03`）的连接完成 TLS 握手后进入 HTTP 分流，其余连接原样透传。浏览器与 MC 客户端可共用同一端口；证书文件变更后新连接自动热重载。

> 注意：TLS 是**全局**配置，不能按端口配置不同证书；启用后所有端口的 TLS 都由网关终止，后端不会再收到原始 TLS 流量。只配 `tls_cert` 或只配 `tls_key` 会直接校验失败。

### 自动证书（ACME）

在顶层 `tls` 段配置 `acme.domains` 即可由网关内置的 lego 客户端通过 DNS-01 自动申请并续期证书。证书直接写入 `tls.tls_cert`/`tls.tls_key`，不产生额外的证书目录：

```yaml
listeners:
  - addr: "0.0.0.0:443"
    backend: "127.0.0.1:8080"

tls:
  tls_cert: "/var/lib/netgw/cert.pem"
  tls_key: "/var/lib/netgw/key.pem"
  acme:
    domains:
      - "zhuyuqinlan.top"
      - "*.zhuyuqinlan.top"
    email: "you@example.com"
    dns_provider: "alidns"
    renew_days: 30
    resolvers: ["223.5.5.5", "119.29.29.29"]
    retries: 2
    credentials:
      ALICLOUD_ACCESS_KEY: "${ALICLOUD_ACCESS_KEY}"
      ALICLOUD_SECRET_KEY: "${ALICLOUD_SECRET_KEY}"
```

- **DNS provider**：内置 `alidns`、`cloudflare`、`dnspod`、`digitalocean`、`duckdns`、`namecheap`、`hetzner`、`gandi`、`vultr`、`linode`；`credentials` 的键名就是该 provider 对应的环境变量名（如 Cloudflare 用 `CF_DNS_API_TOKEN`，DNSPod 用 `DNSPOD_API_KEY`），也可配置 `*_TTL`、`*_PROPAGATION_TIMEOUT` 等可选项。
- **递归 DNS**：`resolvers` 指定 DNS-01 传播校验和 SOA/NS 查询使用的递归 DNS，默认 `223.5.5.5`、`119.29.29.29`，避免本机 `systemd-resolved`（`127.0.0.53`）的负缓存导致误判；留空则沿用 `/etc/resolv.conf`。
- **重试**：`retries` 为失败后的重试次数（默认 2），按指数退避（10s、20s…，上限 2m）重试；仅对网络、DNS 传播超时、ACME 服务端 5xx 等可重试错误生效，ACME 速率限制或凭据类错误会立即失败。
- **首次启动**：证书不存在时同步申请（需要 DNS 传播，可能耗时数分钟）；申请失败则启动报错。
- **续期**：启动后每 12 小时检查一次，剩余有效期小于 `renew_days` 才续期；续期失败保留旧证书继续服务并在下一轮重试。
- **落盘**：只写最终证书与私钥到 `tls.tls_cert`/`tls.tls_key`；账户私钥与注册信息仅保存在内存中，不产生账户文件或临时文件。续期后由现有热重载生效。
- **凭据**：值为 `"${XXX}"` 时读取环境变量，避免明文写入配置。
- **测试**：`ca_dir` 可指向 Let's Encrypt staging，规避生产速率限制。
- 服务以 `netgw` 用户运行时，`tls.tls_cert`/`tls.tls_key` 所在目录需该用户可写。

常见 provider 的凭据键名（即 lego 使用的环境变量名）：

| dns_provider | 必填凭据 | 可选凭据 |
|---|---|---|
| `alidns` | `ALICLOUD_ACCESS_KEY`、`ALICLOUD_SECRET_KEY` | `ALICLOUD_REGION_ID`、`ALICLOUD_SECURITY_TOKEN` |
| `cloudflare` | `CF_DNS_API_TOKEN`（或 `CF_API_EMAIL` + `CF_API_KEY`） | `CF_ZONE_API_TOKEN` |
| `dnspod` | `DNSPOD_API_KEY` | `DNSPOD_TTL`、`DNSPOD_PROPAGATION_TIMEOUT` |
| `digitalocean` | `DO_AUTH_TOKEN` | `DO_TTL`、`DO_PROPAGATION_TIMEOUT` |
| `duckdns` | `DUCKDNS_TOKEN` | `DUCKDNS_PROPAGATION_TIMEOUT` |
| `namecheap` | `NAMECHEAP_API_USER`、`NAMECHEAP_API_KEY` | `NAMECHEAP_SANDBOX` |
| `hetzner` | `HETZNER_API_KEY` | `HETZNER_TTL` |
| `gandi` | `GANDI_API_KEY` | `GANDI_TTL` |
| `vultr` | `VULTR_API_KEY` | `VULTR_TTL` |
| `linode` | `LINODE_TOKEN` | `LINODE_TTL` |

新增 provider 只需在 `internal/acme/providers.go` 注册对应构造函数。

生成自签证书（仅测试）：

```bash
go run crypto/tls/generate_cert.go --host 127.0.0.1
```

> 内置解析器支持嵌套映射、`- ` 列表、双引号键值、`#` 注释，不支持锚点、多行字符串等完整 YAML 语法。
>
> **从 1.2.x 升级**：配置格式变更为顶层 `listeners` 列表（旧的
> `server.listen` / 顶层 `backend` / `routes.http` 不再生效，会被静默
> 忽略并回退默认配置），需按上方示例迁移。

## 构建与发布

```bash
make build          # 本机
make linux-amd64    # 交叉编译
make linux-arm64
make test race vet  # 测试 / 竞态 / 静态检查
```

发布：

```bash
git tag v1.1.0
git push origin v1.1.0
```

GitHub Actions 依次执行测试 → 6 平台构建 → 打包 ZIP/DEB/RPM → GPG 签名 deb/rpm →
产物校验 → 生成 `SHA256SUMS` → 创建 Release。
Release 说明自动汇总上个 Tag 以来的提交；发行包统一命名为 `netgw-<版本>-<平台>-<架构>.<扩展名>`。

## systemd 手动部署

```bash
sudo install -m755 netgw-<版本>-linux-amd64 /usr/sbin/netgw
sudo mkdir -p /etc/netgw && sudo cp config.yaml /etc/netgw/
sudo cp deploy/netgw.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now netgw
```

## 项目结构

```text
netgw/
├── cmd/gateway/      # 入口：配置加载、日志、信号处理
├── internal/
│   ├── config/       # 配置结构与 YAML 子集解析器
│   ├── acme/         # 内置 ACME 证书申请/续期与 provider 注册（lego）
│   ├── gateway/      # 监听、TLS 嗅探、端口处理链、优雅退出
│   └── proxy/        # 前缀路由、路由级静态站点 + ReverseProxy
├── deploy/           # systemd 服务文件
├── scripts/          # 构建、打包、产物校验、本地运行
├── config.yaml       # 全注释通用模板
└── Makefile          # make run 本地运行
```

## 故障排查

| 现象 | 原因 / 处理 |
| --- | --- |
| `bind: address already in use` | 端口被占用：`ss -ltnp \| grep 7822`，或修改对应端口的 `addr` |
| 返回 502 | 后端未启动或不可达，检查对应 listener/route 的 `backend` |
| HTTPS 无法访问 | 确认 `tls.tls_cert`/`tls.tls_key` 均已配置、服务账号可读且证书未过期 |
| ACME 申请失败 | 检查 `tls.acme.email`、所选 `dns_provider` 的凭据与 DNS 解析权限；域名需托管在该 provider 上；必要时先用 `ca_dir` 指向 staging 调试 |
| ACME 无法写证书 | 确认 `tls.tls_cert`/`tls.tls_key` 所在目录对运行账号（`netgw`）可写 |
| 静态站点 404 变成反代 | `web_root` 下文件不存在会回退反代到 backend，属预期行为 |
| `bind: permission denied` | 端口 < 1024 需 `CAP_NET_BIND_SERVICE` 或改用高端口 |
| SELinux 拒绝 `name_connect` / `name_bind` | 二进制必须位于 `/usr/sbin`（`bin_t`）；确认 `ls -Z /usr/sbin/netgw`，旧版装在 `/usr/lib/netgw` 的请升级到 1.2.1+ |

日志通过 `log/slog` 输出到 stderr，不记录请求体等敏感数据。

## 开源协议

[MIT License](./LICENSE)。发行包均附带完整协议文本，DEB/RPM 安装后位于 `/usr/share/doc/netgw/copyright`。
