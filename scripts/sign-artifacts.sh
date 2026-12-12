#!/usr/bin/env bash
# 为 dist/ 下的 deb/rpm 添加 GPG 签名（幂等）。
#
# 前置条件：
#   - GNUPGHOME 指向已导入私钥的 GPG 主目录
#   - GPG_KEY_ID 为签名密钥指纹或 key ID
#   - 已安装 debsigs（deb）与 rpmsign（rpm）
#
# 用法: sign-artifacts.sh [dist-dir]
set -euo pipefail

dist="${1:-dist}"
: "${GPG_KEY_ID:?sign-artifacts: 未设置 GPG_KEY_ID}"
: "${GNUPGHOME:?sign-artifacts: 未设置 GNUPGHOME}"

die() { echo "sign-artifacts: ERROR: $*" >&2; exit 1; }

command -v debsigs >/dev/null 2>&1 || die "未找到 debsigs（apt-get install debsigs）"
command -v rpmsign >/dev/null 2>&1 || die "未找到 rpmsign（apt-get install rpm）"
command -v gpg >/dev/null 2>&1 || die "未找到 gpg"
gpgbin="$(command -v gpg)"

shopt -s nullglob
debs=("$dist"/*.deb)
rpms=("$dist"/*.rpm)
[[ ${#debs[@]} -gt 0 || ${#rpms[@]} -gt 0 ]] || die "在 $dist 中没有 deb/rpm 可签名"

signed=0
for deb in "${debs[@]}"; do
  if ar t "$deb" 2>/dev/null | grep -qx "_gpgorigin"; then
    echo "sign-artifacts: 已签名，跳过 $deb"
    continue
  fi
  debsigs --sign=origin --default-key "$GPG_KEY_ID" "$deb"
  # debsigs 遇到无法解析的成员格式（如 dpkg-deb 的 zstd）会返回成功但只签
  # debian-binary，这里立刻用同一套逻辑验签，避免发布损坏的 _gpgorigin。
  "$(dirname "${BASH_SOURCE[0]}")/verify-deb-signature.sh" "$deb" >/dev/null \
    || die "debsigs 生成的 deb 签名无效（成员压缩格式不受支持？）: $deb"
  echo "sign-artifacts: 已签名 $deb"
  signed=$((signed + 1))
done

for rpm in "${rpms[@]}"; do
  sig="$(rpm -qp --queryformat '%{SIGPGP:pgpsig}%{RSAHEADER:pgpsig}%{DSAHEADER:pgpsig}%{SIGGPG:pgpsig}' "$rpm" 2>/dev/null || true)"
  if [[ "$sig" == *"Key ID"* ]]; then
    echo "sign-artifacts: 已签名，跳过 $rpm"
    continue
  fi
  # Ubuntu 的 rpm 把 __gpg 指向不存在的 gpg2，这里显式指定 gpg。
  rpmsign --addsign \
    --define "_gpg_name $GPG_KEY_ID" \
    --define "_gpg_path $GNUPGHOME" \
    --define "__gpg $gpgbin" \
    "$rpm"
  echo "sign-artifacts: 已签名 $rpm"
  signed=$((signed + 1))
done

echo "sign-artifacts: 完成，新增签名 $signed 个"
