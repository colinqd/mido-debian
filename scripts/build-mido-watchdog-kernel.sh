#!/usr/bin/env bash
# Reproducible, non-deploying handset-config build for Redmi Note 4X (mido).
# This script never flashes, edits boot partitions/extlinux, or reboots.
set -euo pipefail

usage() {
    echo "Usage: $0 ORIGINAL_CONFIG CLEAN_PINNED_KERNEL_CLONE EMPTY_OUTPUT_DIR" >&2
    echo "The source clone must be clean; this script applies the repository patches." >&2
    exit 2
}
[[ $# -eq 3 ]] || usage

CONFIG_INPUT="$(realpath -e "$1")"
KERNEL_SRC="$(realpath -e "$2")"
OUT_DIR="$(realpath -m "$3")"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

EXPECTED_CONFIG_SHA256="20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a"
EXPECTED_CONFIG_SIZE=206597
EXPECTED_KERNEL_COMMIT="78b0b0eb78d0816d285d9e44d02cc35eba66fe40"
MIDO_WDT_DIAGNOSTICS="${MIDO_WDT_DIAGNOSTICS:-0}"
case "$MIDO_WDT_DIAGNOSTICS" in
    0)
        EXPECTED_KERNEL_RELEASE="6.16.3-mido-kpss-wdt-sysfs"
        LOCALVERSION_SUFFIX="-mido-kpss-wdt-sysfs"
        ;;
    1)
        EXPECTED_KERNEL_RELEASE="6.16.3-mido-kpss-wdt-diag"
        LOCALVERSION_SUFFIX="-mido-kpss-wdt-diag"
        ;;
    *)
        echo "FATAL: MIDO_WDT_DIAGNOSTICS must be 0 or 1" >&2
        exit 2
        ;;
esac
ARCH="${ARCH:-arm64}"
CROSS_COMPILE="${CROSS_COMPILE:-aarch64-linux-gnu-}"
JOBS="${JOBS:-2}"
# Keep SCM-derived "+" suffix out of every Kbuild invocation, not just the probe.
export LOCALVERSION=

[[ "$ARCH" == arm64 ]] || { echo "FATAL: ARCH must be arm64" >&2; exit 1; }
[[ -f "$KERNEL_SRC/Makefile" && -f "$KERNEL_SRC/scripts/config" ]] || {
    echo "FATAL: incomplete kernel source tree" >&2; exit 1;
}
actual_commit="$(git -C "$KERNEL_SRC" rev-parse HEAD)"
[[ "$actual_commit" == "$EXPECTED_KERNEL_COMMIT" ]] || {
    echo "FATAL: expected source $EXPECTED_KERNEL_COMMIT, got $actual_commit" >&2; exit 1;
}
[[ -z "$(git -C "$KERNEL_SRC" status --porcelain)" ]] || {
    echo "FATAL: source clone is dirty; do not use the user's working tree" >&2; exit 1;
}

actual_size="$(stat -c '%s' "$CONFIG_INPUT")"
actual_sha="$(sha256sum "$CONFIG_INPUT" | awk '{print $1}')"
[[ "$actual_size" -eq "$EXPECTED_CONFIG_SIZE" && "$actual_sha" == "$EXPECTED_CONFIG_SHA256" ]] || {
    echo "FATAL: original handset config size/hash mismatch" >&2
    echo "size=$actual_size sha256=$actual_sha" >&2
    exit 1
}

mkdir -p "$OUT_DIR"
[[ -z "$(find "$OUT_DIR" -mindepth 1 -maxdepth 1 -print -quit)" ]] || {
    echo "FATAL: output directory must be empty: $OUT_DIR" >&2; exit 1;
}
BUILD_DIR="$OUT_DIR/build"
mkdir -p "$BUILD_DIR"

P1="$REPO_ROOT/patches/0001-dt-bindings-watchdog-qcom-wdt-add-msm8953.patch"
P2="$REPO_ROOT/patches/0002-arm64-dts-qcom-msm8953-add-apss-watchdog.patch"
P3="$REPO_ROOT/patches/0003-watchdog-qcom-add-read-only-kpss-debugfs.patch"
P4="$REPO_ROOT/patches/0004-watchdog-qcom-add-read-only-mpm-counter-correlation.patch"
git -C "$KERNEL_SRC" apply --check "$P1"
git -C "$KERNEL_SRC" apply --check "$P2"
git -C "$KERNEL_SRC" apply "$P1"
git -C "$KERNEL_SRC" apply "$P2"
if [[ "$MIDO_WDT_DIAGNOSTICS" == "1" ]]; then
    git -C "$KERNEL_SRC" apply --check "$P3"
    git -C "$KERNEL_SRC" apply "$P3"
    git -C "$KERNEL_SRC" apply --check "$P4"
    git -C "$KERNEL_SRC" apply "$P4"
fi
git -C "$KERNEL_SRC" diff --check

cp -- "$CONFIG_INPUT" "$OUT_DIR/original-handset.config"
cp -- "$CONFIG_INPUT" "$BUILD_DIR/.config"
"$KERNEL_SRC/scripts/config" --file "$BUILD_DIR/.config" \
    --enable ARCH_QCOM --enable WATCHDOG --enable QCOM_WDT \
    --enable OF --enable COMMON_CLK --enable WATCHDOG_HANDLE_BOOT_ENABLED \
    --enable WATCHDOG_SYSFS \
    --disable WATCHDOG_NOWAYOUT --disable LOCALVERSION_AUTO \
    --set-str LOCALVERSION "$LOCALVERSION_SUFFIX"

if [[ "$MIDO_WDT_DIAGNOSTICS" == "1" ]]; then
    "$KERNEL_SRC/scripts/config" --file "$BUILD_DIR/.config" --enable DEBUG_FS
fi

make -C "$KERNEL_SRC" O="$BUILD_DIR" ARCH="$ARCH" CROSS_COMPILE="$CROSS_COMPILE" olddefconfig
make -C "$KERNEL_SRC" O="$BUILD_DIR" ARCH="$ARCH" CROSS_COMPILE="$CROSS_COMPILE" syncconfig

require_y() {
    grep -qx "CONFIG_$1=y" "$BUILD_DIR/.config" || {
        echo "FATAL: CONFIG_$1 did not resolve to y" >&2; exit 1;
    }
    grep -qx "CONFIG_$1=y" "$BUILD_DIR/include/config/auto.conf" || {
        echo "FATAL: CONFIG_$1 absent from synchronized auto.conf" >&2; exit 1;
    }
}
for symbol in ARCH_QCOM WATCHDOG WATCHDOG_CORE WATCHDOG_SYSFS QCOM_WDT OF COMMON_CLK WATCHDOG_HANDLE_BOOT_ENABLED MODULES; do
    require_y "$symbol"
done
if [[ "$MIDO_WDT_DIAGNOSTICS" == "1" ]]; then
    require_y DEBUG_FS
fi
! grep -qx 'CONFIG_WATCHDOG_NOWAYOUT=y' "$BUILD_DIR/.config"
grep -qx 'CONFIG_WATCHDOG_SYSFS=y' "$BUILD_DIR/.config"
grep -Fqx "CONFIG_LOCALVERSION=\"$LOCALVERSION_SUFFIX\"" "$BUILD_DIR/.config"
! grep -qx 'CONFIG_LOCALVERSION_AUTO=y' "$BUILD_DIR/.config"

release="$(LOCALVERSION= make -s -C "$KERNEL_SRC" O="$BUILD_DIR" ARCH="$ARCH" CROSS_COMPILE="$CROSS_COMPILE" kernelrelease)"
[[ "$release" == "$EXPECTED_KERNEL_RELEASE" ]] || {
    echo "FATAL: unexpected kernelrelease: $release" >&2; exit 1;
}

make -j"$JOBS" -C "$KERNEL_SRC" O="$BUILD_DIR" ARCH="$ARCH" CROSS_COMPILE="$CROSS_COMPILE" Image modules dtbs
IMAGE="$BUILD_DIR/arch/arm64/boot/Image"
DTB="$BUILD_DIR/arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dtb"
[[ -s "$IMAGE" && -s "$BUILD_DIR/vmlinux" && -s "$DTB" ]] || {
    echo "FATAL: required Image/vmlinux/DTB output missing" >&2; exit 1;
}
"${CROSS_COMPILE}nm" "$BUILD_DIR/vmlinux" > "$OUT_DIR/vmlinux.nm"
grep -Eq '[[:space:]][tT] qcom_wdt_probe([[:space:]]|$)' "$OUT_DIR/vmlinux.nm"
module_count="$(find "$BUILD_DIR" -type f -name '*.ko' | wc -l)"
[[ "$module_count" -gt 0 ]]
[[ "$(sha256sum "$CONFIG_INPUT" | awk '{print $1}')" == "$EXPECTED_CONFIG_SHA256" ]]

{
    echo "result=PASS"
    echo "kernel_commit=$actual_commit"
    echo "kernelrelease=$release"
    echo "read_only_kpss_debugfs=$MIDO_WDT_DIAGNOSTICS"
    echo "read_only_mpm_counter_correlation=$MIDO_WDT_DIAGNOSTICS"
    echo "original_config_size=$actual_size"
    echo "original_config_sha256=$actual_sha"
    echo "image_size=$(stat -c '%s' "$IMAGE")"
    echo "module_count=$module_count"
    echo "deployment_performed=no"
    sha256sum "$IMAGE" "$BUILD_DIR/vmlinux" "$DTB"
} | tee "$OUT_DIR/build-manifest.txt"

diff -u "$OUT_DIR/original-handset.config" "$BUILD_DIR/.config" > "$OUT_DIR/handset-config-effective.diff" || true
echo "PASS: build complete; no flashing, boot-entry changes, or reboot performed."
