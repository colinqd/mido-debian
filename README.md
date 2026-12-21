# Debian on Redmi Note 4X (mido)

This repository tracks Debian/Linux bring-up and Qualcomm KPSS watchdog integration for the Xiaomi Redmi Note 4X (`mido`), based on the Qualcomm MSM8953 / Snapdragon 625 SoC.

## Current status — 2026-12-21

**Driver-object, watchdog binding, and mido device-tree static validation have passed. A generic ARM64 full Image/modules CI build is undergoing its final audit. The handset-config build and hardware validation are not complete.**

Verified static evidence from GitHub Actions run #59 (`50542700804`):
- The exact pinned kernel source was fetched and both MSM8953 candidate patches applied.
- `CONFIG_ARCH_QCOM=y`, `CONFIG_WATCHDOG=y`, and `CONFIG_QCOM_WDT=y` were selected.
- The pinned Qualcomm watchdog driver compiled as an AArch64 object.
- The patched Qualcomm watchdog binding passed `dt_binding_check`.
- The mido DTB containing the MSM8953 APSS watchdog node compiled and passed `dt-validate`.

The candidate DT node describes register range `0x0b017000/0x1000`, Bark SPI 3 (rising edge), Bite SPI 4 (level high), and the MSM8953 sleep clock. These IRQ settings are supported by a downstream MSM8953-specific patch series and have passed static validation; they have not been verified on this handset.

The generic full-kernel workflow has exposed several final-shell-audit defects after reaching the Image/modules build. Run #76 completed `make Image modules` and passed the Image/vmlinux existence checks, but its symbol-check pipeline failed under `pipefail`. The workflow was rewritten without that pipeline in commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`; Run #81 (`50712129160`) is the current verification attempt. See the status report for exact run outcomes.

## Handset build prerequisite

The original handset kernel config was recorded at:

`D:\\mido-debian\\config-6.16.3-calicocat-msm8953+`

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
