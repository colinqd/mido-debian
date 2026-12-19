# Qualcomm KPSS watchdog integration — audit status

**Status: BLOCKED / NOT VALIDATED.**
This document records the last captured build attempt and subsequent source-level audit. It is not a claim that the hardware watchdog works.

## Target and source baseline

- Device: Xiaomi Redmi Note 4X (`mido`)
- SoC: Qualcomm MSM8953 / Snapdragon 625
- OS target: Debian 13
- Source repository: https://github.com/msm8953-mainline/linux
- Exact source commit: `78b0b0eb78d0816d285d9e44d02cc35eba66fe40` — verified in GitHub. The earlier “not found” result was caused by a SHA transcription error.
- The commit message/date match the local audit. The local base blob IDs for `qcom-wdt.c` and the mido board DTS match the exact commit's GitHub blob IDs, confirming the local source baseline.
- The later `6.16.3/main` branch tip is not used as a replacement baseline.
- Build environment previously reported: WSL Ubuntu, AArch64 cross compiler GCC 11.4.0.

## Remote CI results

GitHub Actions run #4 (`50458974856`) completed successfully for the first workflow revision:

- Exact pinned source commit fetch and verification passed.
- `CONFIG_ARCH_QCOM=y`, `CONFIG_WATCHDOG=y`, and `CONFIG_QCOM_WDT=y` assertions passed.
- Kernel release was `6.16.3-g78b0b0eb78d0`, unique and with no trailing `+`, but it did not contain the configured `-mido-kpss-ci` suffix. This is a partial pass, not full release-isolation acceptance.
- `drivers/watchdog/qcom-wdt.o` compiled as an AArch64 relocatable object; SHA-256: `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`.
- Upstream qcom-wdt binding validation passed.

This proves the pinned driver compiles under the tested ARM64 config and the existing binding schema validates. It does not validate the MSM8953-specific node or prove hardware behavior.

The expanded workflow applies the MSM8953 binding/DTS candidate patches, compiles the driver, validates the patched binding, builds `msm8953-xiaomi-mido.dtb`, and runs `dt-validate`.

Runs #42/#43 (`50542332225` / `50542337508`) passed:
- Exact pinned source fetch and both patch applications.
- `CONFIG_ARCH_QCOM=y`, `CONFIG_WATCHDOG=y`, `CONFIG_QCOM_WDT=y`.
- Synchronized local-version assertions and strict `kernelrelease=6.16.3-mido-kpss-ci`.
- ARM64 `drivers/watchdog/qcom-wdt.o` compilation; its SHA-256 is `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`.
- `dt_binding_check` for the patched Qualcomm watchdog binding.

Both runs then failed before compiling the mido DTB. The workflow passed the full target path `arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dtb` to Kbuild's top-level `%.dtb` rule, which prepends `arch/arm64/boot/dts` again and generated a duplicate path. Workflow commit `bb304673fe813101d0b0a999f2627a4f980afda6` removed the duplicated full path, but basename-only would omit the `qcom/` vendor directory. Latest workflow commit `79814373e7960567d643193102d54425a4c8f86c` now invokes Kbuild with `qcom/msm8953-xiaomi-mido.dtb`, letting the top-level rule prepend `arch/arm64/boot/dts/` once. The actual output path is still used for file existence, `dt-validate`, DTS inspection and SHA-256. This target correction is awaiting CI.

## Last build attempt

The v3 reproducible-build script stopped at its final audit:

```
BUILD_AND_STATIC_AUDIT=FAIL
EXIT_CODE=1
PRESERVED_RUN_DIR=/home/colin/mido-wdt-repro-builds-v3/run-20261219-130441
phone_actions=NONE
boot_partition_modified=no
extlinux_modified=no
reboot_performed=no
```

Captured build configuration:

```
CONFIG_LOCALVERSION="-calicocat-msm8953-wdt"
# CONFIG_LOCALVERSION_AUTO is not set
# CONFIG_WATCHDOG is not set
```

With `CONFIG_WATCHDOG` disabled, the Qualcomm watchdog driver was not selected.

Observed outputs included:

- `build/vmlinux` (114 MiB)
- `build/arch/arm64/boot/Image` (29 MiB)
- `build/arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dtb` (67 KiB)
- `build/drivers/watchdog/qcom-wdt.o` was absent

The script also reported that the resulting kernel release was not isolated from the original kernel:

```
FATAL: kernelrelease is not isolated from original kernel: 6.16.3-calicocat-msm8953-wdt+
```

The reviewed `scripts/setlocalversion` logic shows that an unset `LOCALVERSION` can trigger the trailing plus when no usable annotated/signed tag is found. The next isolated build should explicitly export `LOCALVERSION=`, retain SCM metadata, and verify the actual `make kernelrelease` output.

Preserved local report:
`/mnt/d/mido-debian/mido-wdt-repro-builds-v3/result-20261219-130441.txt`

Preserved WSL run directory:
`/home/colin/mido-wdt-repro-builds-v3/run-20261219-130441`

## Source-tree changes and disposition

The user's original source worktree contains two uncommitted files and must be preserved:

- `arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dts`
- `drivers/watchdog/qcom-wdt.c`

The local driver edit introduced `QCOM_WDT_ENABLE_IRQ BIT(1)` and related Bark-IRQ handling. This is not safe to carry forward. The verified 6.16.3 candidate driver uses `QCOM_WDT_ENABLE BIT(0)`; the rejected local edit must not be treated as a validated driver fix.

The exact pinned driver already contains Bark pretimeout notification support. It gets the first clock with `devm_clk_get_enabled(dev, NULL)`, requests only IRQ index 0 for Bark, and does not install a second Bite ISR. Its KPSS register offsets are 0x04, 0x08, 0x0c, 0x10 and 0x14 for RST, EN, STS, BARK_TIME and BITE_TIME. Its maximum tick count is 0xFFFFF; with the MSM8953 32768 Hz sleep clock, 30 seconds is within the maximum of approximately 32 seconds.

The mido SoC DTS defines the GIC interrupt parent and a 32768 Hz `sleep_clk`; the mido board DTS currently has no watchdog node. Downstream MSM8953 Android DTS evidence maps IRQ 3 to Bark and IRQ 4 to Bite, but its legacy interrupt flags do not establish the correct modern GIC trigger type.

A Nov 2026 MSM8953-specific patch series now provides platform-specific candidate IRQ flags: Bark SPI 3 rising-edge and Bite SPI 4 level-high. It also adds the MSM8953 compatible to the binding. These are stronger evidence than the earlier cross-SoC guess, but the patch series is not verified as merged into the pinned source. The new CI applies the binding and SoC-DTS candidate patches and checks the mido DTB; hardware behavior remains unproven.

## What has and has not been demonstrated

Demonstrated by the captured logs:

- The kernel build produced an Image and an mido DTB.
- The watchdog Kconfig was disabled in the captured build configuration.
- The Qualcomm watchdog object was not produced.
- The final kernel-release isolation audit failed.
- The script reported no phone actions, no boot-partition changes, no extlinux changes, and no reboot.

Demonstrated by source-level review only:

- The exact pinned driver contains Bark pretimeout support.
- The pinned driver uses KPSS enable bit 0 and the documented KPSS register layout.
- The SoC DTS defines a 32768 Hz sleep clock and GIC interrupt parent.
- The pinned mido board DTS does not itself instantiate the watchdog; the candidate implementation now adds the node at the SoC level in `msm8953.dtsi`.

Not demonstrated:

- That a watchdog-enabled kernel or schema-valid watchdog DTB has been built.
- That `/dev/watchdog0` operation causes a hardware reset.
- That a Bite interrupt or watchdog reset works on the phone.
- That any generated Image/DTB pair is safe to install.

A prior userspace open/kick/stop check is not proof of hardware reset functionality. The earlier no-kick observation did not produce a reset and must not be repeated against this unverified build.

## Required engineering work before any deployment

1. Use the verified exact commit `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`; preserve the user's two uncommitted changes and work only in a disposable snapshot.
2. Explicitly enable `CONFIG_WATCHDOG=y` and `CONFIG_QCOM_WDT=y`; verify the resolved `.config` and resulting `qcom-wdt.o`.
3. Export an explicitly empty `LOCALVERSION` in the build environment and verify `make kernelrelease` without suppressing the audit.
4. Validate the platform-specific candidate Bark/Bite flags and compatible against the exact binding; compile the mido DTB and inspect final cells and artifact hashes.
5. Review CI output and prepare the recovery-safe first-boot plan.
6. Only after those gates pass, consider a controlled first boot that leaves the known-good default boot entry intact. Hardware Bite/reset testing requires a separate explicit go-ahead and a recovery plan.

## Safety and deployment status

No deployable watchdog-enabled kernel or validated watchdog patch is included in this repository at this stage. Do not flash or select the generated artifacts for normal boot. The known-good default boot entry and boot partition were reported unchanged by the failed v3 run.
