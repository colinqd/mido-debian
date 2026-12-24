# Qualcomm KPSS watchdog integration — audit status

**Status: DRIVER/DT STATIC CI AND GENERIC ARM64 IMAGE/MODULES CI PASSED; ORIGINAL HANDSET CONFIG RECEIVED AND HASH-VERIFIED; TARGET BUILD AND HARDWARE VALIDATION PENDING.**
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

Latest static-validation run #59 (`50542700804`) passed. Generic full ARM64 Image/modules audit Run #81 (`50712129160`) completed successfully. Strengthened Kconfig and full Image/modules run #82 (`51247218078`) also completed successfully across all 12 steps. Run #83 (`51259709713`) completed successfully with all 15 job steps green. It added and passed the Bash syntax check for the handset build script, confirmed `CONFIG_MODULES=y`, fetched the exact pinned source, applied both patches, compiled the driver, validated the binding and mido DTB, and linked generic CI-config Image/modules. The workflow now watches `scripts/**` and exports empty `LOCALVERSION` for the full CI build.

GitHub Actions run #59 (`50542700804`) completed successfully with all steps green:
- Exact pinned kernel source fetch and both MSM8953 candidate patch applications.
- Resolved ARM64 Kconfig: `CONFIG_ARCH_QCOM=y`, `CONFIG_WATCHDOG=y`, `CONFIG_QCOM_WDT=y`.
- Synchronized local-version settings and exact kernelrelease `6.16.3-mido-kpss-ci`.
- AArch64 `drivers/watchdog/qcom-wdt.o` compilation. SHA-256: `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`.
- `dt_binding_check` for the patched Qualcomm watchdog binding.
- Mido DTB compilation and `dt-validate` against the processed schemas.

The compiled DTB SHA-256 is:

```
477018156d445634b5ed0ec19f9cf3a1fba590f02614744a18ab5491bac2194b
```

The DTB decompilation printed the following node:

```dts
watchdog@b017000 {
    compatible = "qcom,apss-wdt-msm8953", "qcom,kpss-wdt";
    reg = <0xb017000 0x1000>;
    interrupts = <0x00 0x03 0x01 0x00 0x04 0x04>;
    clocks = <0x43>;
};
```

The decoded interrupt cells correspond to Bark SPI 3 / edge-rising and Bite SPI 4 / level-high. The clock phandle refers to the MSM8953 `sleep_clk`. `dt-validate -l qcom-wdt` returned success. DTC emitted warnings about existing I2C/SPI nodes sharing unit addresses and a single-child CAMSS graph node; none referenced the watchdog node. These warnings are recorded, not suppressed.

This is a **static source/config/driver-object/DTB validation pass**, not a full target kernel build. The workflow uses a CI defconfig. It does not build the complete handset Image/modules bundle using the original device config, and it does not prove that Bark/Bite/reset works on the phone. No CI artifact from this defconfig is approved for flashing.

Run #4 (`50458974856`) separately passed the original qcom-wdt.o build and upstream binding check. Runs #42/#43 passed the corrected kernelrelease, driver and binding checks but exposed the Kbuild DTB target path issue; the target was corrected to `qcom/msm8953-xiaomi-mido.dtb`. Run #59 validates the corrected target on the static-validation branch revision.

## Full CI Image/modules audit

Run #73 (`50543413876`) and Run #75 (`50582894270`) passed source, driver, binding and mido-DTB stages and emitted extensive module-link output, but their final shell checks failed due to malformed quoting.

Run #76 (`50653538221`) passed all static steps and produced extensive module-link output, then failed at the symbol assertion with `printf: write error: Broken pipe`. The script had already returned successfully from `make Image modules`, passed the non-empty `Image` and `vmlinux` checks, and generated the `nm` symbol table before this failure. The cause was `printf ... | grep -q ...` under `set -o pipefail`: grep exits as soon as it finds the symbol, closing the pipe while printf is still writing. The observed SIGPIPE therefore strongly suggests that the symbol pattern matched, but the pipeline as a whole failed under `pipefail`, so the symbol assertion is not counted as a completed check until Run #81 confirms it without a pipe. This is a shell-check defect, not evidence of a kernel compiler/linker failure.

Run #77 (`50711938332`) failed before any job steps were created because an attempted narrow text replacement left the workflow file malformed. It is not a kernel build result.

The final workflow step has now been rebuilt in full in commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`. It writes the `nm` output to `$RUNNER_TEMP/vmlinux.nm` and checks the file directly using `grep -Eq`, with no producer/consumer pipeline. The regex is `[[:space:]][tT] qcom_wdt_probe([[:space:]]|$)`. The full shell fragment passed `bash -n`; a simulation of the symbol assertion passed with `set -euo pipefail`. GitHub accepted the corrected workflow; Run #81 (`50712129160`) has now completed successfully.

Run #81 (`50712129160`, workflow commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`) completed successfully. The job passed all 12 steps, including non-empty `Image` and `vmlinux`, exact `qcom_wdt_probe` symbol presence, kernelrelease `6.16.3-mido-kpss-ci`, and 1,388 generated `.ko` files. Image size: 48,523,776 bytes. Image SHA-256: `a965f550fdc32a2ef6621f26cf89d7505d03305cc3e1977c5a517816a2b03b82`; vmlinux SHA-256: `ecd06041e21b4d23965fb777f3af1b64f6240475b3693490590a6ecb3bcb2b67`. This closes the generic ARM64 full Image/modules CI gate. The run uses CI `defconfig`, not the original handset config; it is not a deployable mido image and must not be flashed.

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

The mido SoC DTS defines the GIC interrupt parent and a 32768 Hz `sleep_clk`; the unmodified board/source baseline did not instantiate the watchdog. A Nov 2026 MSM8953-specific downstream patch series provided platform-specific candidate IRQ flags (Bark SPI 3 rising-edge; Bite SPI 4 level-high) and the MSM8953 compatible. The reviewed adaptation has now passed source patch application, patched binding validation, DTB compilation and `dt-validate` in CI. The series itself remains downstream evidence rather than a change already merged into the pinned source; runtime trigger and reset behavior remain unproven.

## What has and has not been demonstrated

Demonstrated by GitHub Actions run #59:

- ARM64 Kconfig enables ARCH_QCOM, WATCHDOG and QCOM_WDT.
- Exact isolated CI kernelrelease is `6.16.3-mido-kpss-ci`.
- The pinned Qualcomm driver object compiles successfully as an AArch64 relocatable object.
- The MSM8953-compatible binding passes `dt_binding_check`.
- The mido DTB compiles with the SoC-level watchdog node, and the compiled DTB passes `dt-validate`.
- The compiled node decodes to register range 0x0b017000/0x1000, Bark SPI 3 rising-edge, Bite SPI 4 level-high, and the sleep clock phandle.
- Driver object and DTB hashes are recorded above.

Demonstrated by the preserved v3 local build log:

- An Image and mido DTB were produced under a config with `CONFIG_WATCHDOG` disabled.
- `qcom-wdt.o` was absent and kernel-release isolation failed.
- The script reported no phone actions, boot-partition changes, extlinux changes or reboot.

Not demonstrated:

- A complete kernel Image/modules bundle built with the handset's actual saved configuration plus the watchdog integration.
- That `/dev/watchdog0` operation causes a hardware reset.
- That a Bite interrupt or watchdog reset works on the phone.
- That any generated Image/DTB pair is safe to install.

A prior userspace open/kick/stop check is not proof of hardware reset functionality. The earlier no-kick observation did not produce a reset and must not be repeated against this unverified build.

## Original handset config — received and verified

The user supplied the original file `config-6.16.3-calicocat-msm8953+` on 2026-12-24. The mounted file was read and hashed directly:

```
size:   206597 bytes
SHA256: 20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a
```

Both values exactly match the prior phone/Windows transcript for `/boot/config-6.16.3-calicocat-msm8953+`; this closes the original-config provenance/input gate.

Selected config facts from the supplied file:

- `CONFIG_ARM64=y`, `CONFIG_ARCH_QCOM=y`, `CONFIG_OF=y`, `CONFIG_COMMON_CLK=y`, and `CONFIG_MODULES=y`.
- `CONFIG_WATCHDOG` is explicitly not set; `CONFIG_WATCHDOG_CORE`, `CONFIG_QCOM_WDT`, and `CONFIG_WATCHDOG_HANDLE_BOOT_ENABLED` are absent from the saved config. The guarded build must enable the required watchdog options and verify their resolved values after `olddefconfig`/ `syncconfig`.
- Original `CONFIG_LOCALVERSION="-calicocat-msm8953"`; `CONFIG_LOCALVERSION_AUTO` is disabled. The prepared script deliberately changes the build copy to `-mido-kpss-wdt` and exports an empty environment `LOCALVERSION` for all Kbuild invocations, then asserts exact `kernelrelease`.
- The supplied config is not modified. The build script checks its size and SHA-256 before and after the build.

The target build is now unblocked by the missing input, but has **not yet been executed**. The next technical action is to run `scripts/build-mido-watchdog-kernel.sh` with this exact config, a clean disposable clone at pinned commit `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`, and a new empty output directory. Then audit Image/modules/DTB, module vermagic, sizes, hashes, boot layout and rollback. The uploaded config should not be committed to the public repository solely to trigger CI without explicit approval. No phone-side action is authorized or implied by this config upload.

## Required engineering work before any deployment

1. Obtain the original saved kernel configuration at `D:\\mido-debian\\config-6.16.3-calicocat-msm8953+` and verify SHA-256 `20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a`; the present CI defconfig is not a substitute.
2. In an isolated Linux-filesystem worktree, apply only the reviewed binding/DTS patches to the exact pinned baseline and merge the required watchdog options into a copy of the device config. Preserve the user's two original uncommitted files unchanged.
3. Build the full kernel Image and required modules against that device config; verify the kernelrelease, module vermagic, driver inclusion, DTB compatibility, artifact sizes and SHA-256 hashes.
4. Audit the deployment bundle against the existing boot layout and retained backups. Prepare a recovery-safe, one-time alternate boot entry while leaving the known-good default `Debian` entry unchanged.
5. Only when full-build and recovery audits pass should the user be notified for the first boot. Hardware Bite/reset testing remains a separate explicit user gate and must not repeat the previous no-kick test.

## Safety and deployment status

No deployable watchdog-enabled kernel or validated watchdog patch is included in this repository at this stage. Do not flash or select the generated artifacts for normal boot. The known-good default boot entry and boot partition were reported unchanged by the failed v3 run.
