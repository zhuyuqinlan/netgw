#!/usr/bin/env bash
# 校验 debsigs 写入 .deb 的 _gpgorigin 签名。
#
# debsigs 对 debian-binary、control.tar.*、data.tar.* 的字节流做分离签名，
# 这里按相同顺序拼接后用 gpg 校验，不依赖 debsig-verify 的 policy 配置。
#
# 用法: verify-deb-signature.sh <file.deb> [file.deb...]
# 需要先导入发布公钥（gpg --import netgw-signing-key.asc）。
set -euo pipefail

die() { echo "verify-deb-signature: FAIL: $*" >&2; exit 1; }
[[ $# -gt 0 ]] || die "用法: verify-deb-signature.sh <file.deb> [file.deb...]"
command -v gpg >/dev/null 2>&1 || die "未找到 gpg"
command -v ar >/dev/null 2>&1 || die "未找到 ar"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

for deb in "$@"; do
  [[ -s "$deb" ]] || die "文件不存在或为空: $deb"
  members="$(ar t "$deb")"
  grep -qx "_gpgorigin" <<<"$members" || die "$deb 缺少 _gpgorigin 签名"
  ctrl="$(grep -E '^control\.tar(\.(gz|xz|zst))?$' <<<"$members" | head -1)"
  data="$(grep -E '^data\.tar(\.(gz|xz|zst|bz2|lzma))?$' <<<"$members" | head -1)"
  [[ -n "$ctrl" && -n "$data" ]] || die "$deb 缺少 control/data 成员"

  ar p "$deb" debian-binary >"$work/msg"
  ar p "$deb" "$ctrl" >>"$work/msg"
  ar p "$deb" "$data" >>"$work/msg"
  ar p "$deb" "_gpgorigin" >"$work/sig"

  if gpg --batch --verify "$work/sig" "$work/msg" >/dev/null 2>&1; then
    echo "verify-deb-signature: ok: $deb"
  else
    die "$deb 签名校验失败"
  fi
done
