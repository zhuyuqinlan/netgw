#!/usr/bin/env bash
# 校验 dist/ 下 deb/rpm 的 GPG 签名，并确认签名密钥为 GPG_KEY_ID。
#
# 用法: GNUPGHOME=<keyring> GPG_KEY_ID=<fingerprint> verify-signatures.sh [dist-dir]
set -euo pipefail

dist="${1:-dist}"
: "${GPG_KEY_ID:?verify-signatures: 未设置 GPG_KEY_ID}"
: "${GNUPGHOME:?verify-signatures: 未设置 GNUPGHOME}"

die() { echo "verify-signatures: FAIL: $*" >&2; exit 1; }
ok() { echo "verify-signatures: ok: $*"; }

command -v gpg >/dev/null 2>&1 || die "未找到 gpg"
command -v rpm >/dev/null 2>&1 || die "未找到 rpm"
command -v ar >/dev/null 2>&1 || die "未找到 ar"

short_id="${GPG_KEY_ID: -16}"
shopt -s nullglob

debs=("$dist"/*.deb)
rpms=("$dist"/*.rpm)
[[ ${#debs[@]} -gt 0 || ${#rpms[@]} -gt 0 ]] || die "在 $dist 中没有 deb/rpm 可校验"

if [[ ${#debs[@]} -gt 0 ]]; then
  "$(dirname "${BASH_SOURCE[0]}")/verify-deb-signature.sh" "${debs[@]}"
  for deb in "${debs[@]}"; do
    # 确认签名确实来自预期密钥（避免导入多把公钥时误判）。
    members="$(ar t "$deb")"
    ctrl="$(grep -E '^control\.tar(\.(gz|xz|zst))?$' <<<"$members" | head -1)"
    data="$(grep -E '^data\.tar(\.(gz|xz|zst|bz2|lzma))?$' <<<"$members" | head -1)"
    work="$(mktemp -d)"
    ar p "$deb" debian-binary >"$work/msg"
    ar p "$deb" "$ctrl" >>"$work/msg"
    ar p "$deb" "$data" >>"$work/msg"
    ar p "$deb" "_gpgorigin" >"$work/sig"
    status="$(gpg --batch --status-fd 1 --verify "$work/sig" "$work/msg" 2>/dev/null || true)"
    rm -rf "$work"
    grep -q "^\[GNUPG:\] VALIDSIG $GPG_KEY_ID " <<<"$status" \
      || die "$deb 的签名密钥不是 $GPG_KEY_ID"
    ok "$deb (deb, $short_id)"
  done
fi

for rpm in "${rpms[@]}"; do
  rpm_args=()
  [[ -n "${RPM_DBPATH:-}" ]] && rpm_args+=(--dbpath "$RPM_DBPATH")
  out="$(LC_ALL=C rpm "${rpm_args[@]}" --checksig "$rpm" 2>&1 || true)"
  grep -q "signatures OK" <<<"$out" || die "$rpm 签名校验失败: $out"
  sig="$(rpm -qp --queryformat '%{SIGPGP:pgpsig}%{RSAHEADER:pgpsig}%{DSAHEADER:pgpsig}%{SIGGPG:pgpsig}' "$rpm" 2>/dev/null || true)"
  grep -qi "key id $short_id" <<<"$sig" || die "$rpm 的签名密钥不是 $short_id: $sig"
  ok "$rpm (rpm, $short_id)"
done
