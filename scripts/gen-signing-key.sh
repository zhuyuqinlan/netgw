#!/usr/bin/env bash
# 生成 netgw 发布签名密钥（无口令，供 CI 使用）并导出公钥/私钥。
#
# 用法: gen-signing-key.sh [输出目录]
#   默认输出目录: ~/.config/netgw/release-signing
#   生成文件: private.asc（导入 GitHub secret）、public.asc（分发给用户）
#
# 私钥等同于发布权限，务必只保存到 GitHub Actions secret，不要提交到仓库。
set -euo pipefail

out="${1:-$HOME/.config/netgw/release-signing}"
uid="${NETGW_SIGNING_UID:-netgw Release Signing <release@netgw.invalid>}"

command -v gpg >/dev/null 2>&1 || { echo "未找到 gpg" >&2; exit 1; }

umask 077
mkdir -p "$out"
export GNUPGHOME="$out/gnupg"
mkdir -p "$GNUPGHOME"
chmod 700 "$GNUPGHOME"

if ! gpg --list-secret-keys --with-colons 2>/dev/null | grep -q '^sec:'; then
  echo "生成签名密钥: $uid"
  gpg --batch --passphrase "" --quick-generate-key "$uid" rsa4096 sign 0
fi

fpr="$(gpg --list-secret-keys --with-colons | awk -F: '/^fpr:/{print $10; exit}')"
[[ -n "$fpr" ]] || { echo "未能读取密钥指纹" >&2; exit 1; }

gpg --armor --export-secret-keys "$fpr" >"$out/private.asc"
gpg --armor --export "$fpr" >"$out/public.asc"
chmod 600 "$out/private.asc"
chmod 644 "$out/public.asc"

cat <<EOF
已生成发布签名密钥：
  指纹: $fpr
  私钥: $out/private.asc
  公钥: $out/public.asc

下一步：把 private.asc 的完整内容保存为仓库 Actions secret GPG_PRIVATE_KEY
（Settings -> Secrets and variables -> Actions -> New repository secret）。
注意：不要提交 private.asc。
EOF
