# Debian on Redmi Note 4X (mido)

This repository tracks the Debian/Linux bring-up work for the Xiaomi Redmi Note 4X (codename `mido`, Qualcomm MSM8953).

## Current status

**Qualcomm KPSS hardware watchdog integration is not yet complete or validated.**

The latest reproducible-build attempt generated a kernel Image and device-tree blob, but its final audit failed. The captured build configuration had watchdog support disabled, so the Qualcomm watchdog driver was not built. The generated artifacts must not be treated as a working watchdog-enabled kernel.

See [the watchdog integration status report](docs/qualcomm-kpss-watchdog-status.md) for the exact evidence, known risks, and next engineering steps.

## Safety

- The stock/default boot entry and phone boot partition were not modified by the failed build attempt.
- No reboot or hardware Bite/reset validation was performed as part of that attempt.
- Do not run a no-kick/Bite test against the current unverified image.
- Preserve the original local source worktree and its uncommitted changes.

## Source baseline

Kernel source: https://github.com/msm8953-mainline/linux  
Pinned source commit: `78b0b0eb78d0816d2859d44d02cc35eba66fe40`

This repository is an integration record and project workspace. It does not currently contain a validated, deployable watchdog patch.
