# Debian on Redmi Note 4X (mido)

This repository tracks Debian/Linux bring-up and Qualcomm KPSS watchdog integration for the Xiaomi Redmi Note 4X (`mido`), based on the Qualcomm MSM8953 / Snapdragon 625 SoC.

## Current status — 2026-12-24

**The first handset-config kernel is now booted on the Redmi Note 4X. The Qualcomm platform driver is bound to the MSM8953 APSS watchdog device, and `/dev/watchdog0` is registered. The next build adds the watchdog sysfs interface for read-only parameter inspection.**

### Confirmed on the handset

- Running kernel: `6.16.3-mido-kpss-wdt`.
- Device tree model and compatibility: Xiaomi Redmi Note 4X, `xiaomi,mido`, `qcom,msm8953`.
- Platform device: `/sys/bus/platform/devices/b017000.watchdog`.
- Bound driver: `qcom_wdt`.
- Device-tree compatibles: `qcom,apss-wdt-msm8953`, `qcom,kpss-wdt`.
- Watchdog character devices: `/dev/watchdog` and `/dev/watchdog0`.
- Root filesystem mounted from the expected ext4 partition; Wi-Fi and SSH operational.

### Next build: watchdog sysfs

The first handset build did not enable `CONFIG_WATCHDOG_SYSFS`. The driver source in the pinned kernel gates the watchdog information attributes behind this option, explaining why the watchdog class directory currently exposes only the device metadata and no `identity`, `timeout`, or `nowayout` attributes.

The build script now enables and verifies `CONFIG_WATCHDOG_SYSFS=y`, and assigns the separate release `6.16.3-mido-kpss-wdt-sysfs`. This keeps the currently bootable `6.16.3-mido-kpss-wdt` kernel intact as a known-good fallback. The original handset config remains local; its raw contents are not committed.

The next stage is to rebuild from the exact pinned source and verified original config, audit the resulting image/DTB/modules/initrd, then install the new version as a separate boot entry. No watchdog timeout, stop-feeding, or forced-reset test is authorized by this build step.

### Historical static validation

The pinned Qualcomm watchdog driver and MSM8953 device-tree integration passed the earlier static binding and DTB validation. The candidate node describes register range `0x0b017000/0x1000`, Bark SPI 3 (rising edge), Bite SPI 4 (level high), and the MSM8953 sleep clock. These settings have now achieved driver binding on the handset; actual timeout and reset behavior remain unverified.

## Handset build prerequisite

The original handset kernel config was recorded at:

`D:\mido-debian\config-6.16.3-calicocat-msm8953+`

Recorded size: **206,597 bytes**  
Recorded SHA-256: `20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a`

The file's raw bytes are not available in this repository or the current conversation/library files. The separate WDT-test config and generic CI defconfig are not valid substitutes. The full target Image/modules build must use a copy of the exact original config and verify its SHA-256 before changing any options.

## Safety

- Do not flash or boot a generic CI artifact; it is not a handset-config deployment bundle.
- Do not run another no-kick/Bite test against the unverified image.
- Keep the known-good extlinux default entry `Debian` unchanged until the target build and recovery audit pass.
- Preserve the user's original local source worktree and its two uncommitted changes.
- No phone-side writes, default boot-entry changes, reflashing, or reboot have been performed by this audit work.

## Source baseline

Kernel source: https://github.com/msm8953-mainline/linux  
Pinned commit: `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`

This repository is an integration/audit workspace. It does not yet contain a validated, deployable watchdog-enabled handset kernel.
