# Qualcomm KPSS watchdog integration — audit status

**Status: BLOCKED / NOT VALIDATED.**  
This document records the last captured build attempt. It is not a claim that the hardware watchdog works.

## Target and source baseline

- Device: Xiaomi Redmi Note 4X (`mido`)
- SoC: Qualcomm MSM8953 / Snapdragon 625
- OS target: Debian 13
- Kernel source: https://github.com/msm8953-mainline/linux
- Pinned source commit: `78b0b0eb78d0816d2859d44d02cc35eba66fe40`
- Build environment: WSL Ubuntu, AArch64 cross compiler GCC 11.4.0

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

The Kconfig definition for `QCOM_WDT` is a tristate option that depends on `HAS_IOMEM` and `ARCH_QCOM || COMPILE_TEST`, and selects `WATCHDOG_CORE`. With `CONFIG_WATCHDOG` disabled, the Qualcomm watchdog driver was not built.

Observed outputs included:

- `build/vmlinux` (114 MiB)
- `build/arch/arm64/boot/Image` (29 MiB)
- `build/arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dtb` (67 KiB)
- `build/drivers/watchdog/qcom-wdt.o` was absent

The script also reported that the resulting kernel release was not isolated from the original kernel:

```
FATAL: kernelrelease is not isolated from original kernel: 6.16.3-calicocat-msm8953-wdt+
```

The available evidence establishes the failed isolation check, but does not by itself establish the precise cause of the trailing `+`. The remaining `scripts/setlocalversion` logic and the snapshot's SCM metadata must be checked before changing version-generation behavior.

Preserved local report:
`/mnt/d/mido-debian/mido-wdt-repro-builds-v3/result-20261219-130441.txt`

Preserved WSL run directory:
`/home/colin/mido-wdt-repro-builds-v3/run-20261219-130441`

## Source-tree changes and disposition

The user's original source worktree contains two uncommitted files and must be preserved:

- `arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dts`
- `drivers/watchdog/qcom-wdt.c`

The local driver edit introduced `QCOM_WDT_ENABLE_IRQ BIT(1)` and related Bark-IRQ handling. This is not safe to carry forward: bit 1 is the watchdog wakeup-interrupt enable bit, not a generic Bark IRQ enable. The proposed local ISR change must not be treated as a validated driver fix.

The pinned upstream `drivers/watchdog/qcom-wdt.c` already contains pretimeout notification support. Any isolated rebuild should start from that pinned upstream driver, while retaining the user's original modified worktree untouched.

The proposed device-tree node used:

```dts
watchdog@b017000 {
        compatible = "qcom,kpss-wdt";
        reg = <0x0b017000 0x1000>;
        interrupts = <GIC_SPI 3 IRQ_TYPE_EDGE_RISING>;
        clocks = <&sleep_clk>;
        clock-names = "sleep";
        timeout-sec = <30>;
        status = "okay";
};
```

This interrupt description remains an experiment, not a confirmed MSM8953 binding. The correct interrupt-parent, trigger flags, and whether the platform requires both Bark and Bite interrupt specifiers must be verified against authoritative MSM8953 device-tree/platform evidence before it is used.

## What has and has not been demonstrated

Demonstrated by the captured logs:

- The kernel build produced an Image and an mido DTB.
- The watchdog Kconfig was disabled in the captured build configuration.
- The Qualcomm watchdog object was not produced.
- The final kernel-release isolation audit failed.
- The script reported no phone actions, no boot-partition changes, no extlinux changes, and no reboot.

Not demonstrated:

- That the Qualcomm watchdog driver is present in the kernel.
- That the mido DTB registers the correct Bark/Bite IRQs.
- That `/dev/watchdog0` operation causes a hardware reset.
- That a Bite interrupt or watchdog reset works on the phone.
- That the generated Image/DTB pair is safe to install.

A prior userspace open/kick/stop check is not proof of hardware reset functionality. The earlier no-kick observation did not produce a reset and must not be repeated against this unverified build.

## Required engineering work before any deployment

1. Inspect the full target configuration and establish why `ARCH_QCOM` / `HAS_IOMEM` dependencies are or are not satisfied. Enable watchdog core and the Qualcomm driver only through a configuration that passes Kconfig validation; do not force `COMPILE_TEST` without confirming it is appropriate for this target build.
2. Resolve kernel-release isolation using the actual `scripts/setlocalversion` behavior and SCM metadata. Do not hide the `+` or bypass the audit without understanding it.
3. Build in a disposable snapshot, preserving the user's original worktree and both local modifications.
4. Use the pinned upstream Qualcomm watchdog driver unless a separately reviewed, evidence-backed driver patch is produced.
5. Verify the MSM8953 watchdog register/IRQ description and the compiled DTB, including Bark/Bite interrupt wiring and trigger types.
6. Run static checks and inspect the final kernel config, driver object/module, DTB contents, kernel release, and artifact hashes.
7. Only after those gates pass, consider a controlled first boot that leaves the known-good default boot entry intact. Hardware Bite/reset testing requires a separate explicit go-ahead and a recovery plan.

## Safety and deployment status

No deployable watchdog-enabled kernel or validated watchdog patch is included in this repository at this stage. Do not flash or select the generated artifacts for normal boot. The known-good default boot entry and boot partition were reported unchanged by the failed v3 run.
