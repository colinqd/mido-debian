# Debian-on-mido task list and progress

Last updated: 2026-12-19 (UTC)

Target: Xiaomi Redmi Note 4X (mido), Qualcomm MSM8953, Debian 13.

## Overall status

**BLOCKED — Qualcomm KPSS watchdog integration is not complete or deployable.** The previously recorded source SHA `78b0b0eb78d0816d2859d44d02cc35eba66fe40` does not exist in `msm8953-mainline/linux` (GitHub API returns 422, no commit found). The repository and its `6.16.3/main` branch do exist. The branch currently resolves to commit `867f4c8fab6754c5ad8939ec423e5fb44a88237a`; this is a candidate source reference, **not yet proven to be the exact parent of the user's local calicocat tree**. Do not silently substitute it for the local checkout's actual HEAD.

The exact `6.16.3/main` source files have now been inspected. Its Qualcomm watchdog driver already supports Bark pretimeout notification; no driver patch is currently justified. The board DTS does not yet instantiate the watchdog. The platform watchdog address, IRQ ordering, clock source and interrupt-controller topology are corroborated, but the modern GIC trigger flags remain unresolved.

## Work breakdown

| ID | Task | Status | Evidence / exit criteria |
|---|---|---|---|
| MIDO-01 | Preserve original user source worktree and its two uncommitted changes | DONE | Original DTS and driver edits are recorded; do not reset, clean, or overwrite. |
| MIDO-02 | Preserve failed v3 build evidence | DONE | Run directory/report retained; phone, boot partition, extlinux and reboot untouched. |
| MIDO-03 | Reject unsafe local Bark IRQ driver edit | DONE | Bit 1 is not a generic Bark IRQ enable; do not carry the local driver edit forward. |
| MIDO-04 | Correct target watchdog Kconfig | ANALYSIS COMPLETE; BUILD PENDING | QCOM_WDT is nested under WATCHDOG; explicitly enable WATCHDOG=y and QCOM_WDT=y and verify the resolved .config. |
| MIDO-05 | Fix kernel-release isolation | ROOT CAUSE IDENTIFIED; BUILD PENDING | Explicitly set LOCALVERSION to the empty string in the isolated build and verify make kernelrelease. |
| MIDO-06 | Establish exact source baseline | PARTIALLY RESOLVED | Recorded SHA is invalid. Candidate `6.16.3/main` head is `867f4c8fab6754c5ad8939ec423e5fb44a88237a`. Compare this with the preserved local checkout HEAD before using it as the build baseline. |
| MIDO-07 | Verify MSM8953 watchdog DT and Bark/Bite IRQ wiring | PARTIALLY RESOLVED | SoC DTS: GIC interrupt parent, 3-cell GIC specifier, 32.768 kHz sleep_clk. Downstream MSM8953 sources map IRQ 3=Bark and 4=Bite. Modern trigger flags remain unproven. |
| MIDO-08 | Build and statically audit driver, config, DTB and artifacts | NOT STARTED | Require qcom-wdt.o, resolved .config, schema-valid DTB, kernelrelease isolation, hashes and passing static checks. |
| MIDO-09 | Controlled first-boot readiness review | NOT STARTED | Only after MIDO-04 through MIDO-08 pass; retain known-good default boot entry and recovery route. |
| MIDO-10 | Hardware Bark/Bite/reset validation | NOT STARTED — USER GATE | No no-kick/Bite test until static gates pass and a controlled experiment is ready. Notify user at this stage. |
| MIDO-11 | Release and merge validated implementation | NOT STARTED | Publish reproducible build instructions, evidence, hashes, limitations and recovery steps; merge only after review/acceptance. |

## Newly verified engineering findings

### Exact source repository and candidate branch

- Repository: https://github.com/msm8953-mainline/linux (public; default branch `master`).
- The previously recorded SHA `78b0b0eb78d0816d2859d44d02cc35eba66fe40` is invalid in this repository.
- Branch `6.16.3/main` resolves to `867f4c8fab6754c5ad8939ec423e5fb44a88237a`.
- The source files fetched at that branch have these blob IDs:
  - `drivers/watchdog/qcom-wdt.c`: `dfaac5995c84c1f377023e6e62770c5548528a4c`
  - `arch/arm64/boot/dts/qcom/msm8953.dtsi`: `fa3018da38691addb19e3c07275785d81ce194b5`
  - `arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dts`: `9b6a23f3a818efd6caf2cdcd76e72b742ad172ac`
  - `Documentation/devicetree/bindings/watchdog/qcom-wdt.yaml`: `49e2b807db0bc9d3edfc93ec41ad0df0b74ed032`
- The candidate branch's qcom-wdt.c matches the currently fetched repository master driver blob. This does not prove that the user's local custom tree has no other source changes.
- The local checkout's exact HEAD must be compared with the candidate before creating a patch or rebuilding. Preserve both uncommitted local files.

### Kconfig

- `drivers/watchdog/Kconfig` places `QCOM_WDT` inside `if WATCHDOG`.
- `QCOM_WDT` depends on `HAS_IOMEM` and `ARCH_QCOM || COMPILE_TEST`, and selects `WATCHDOG_CORE`.
- The failed v3 `.config` had `CONFIG_WATCHDOG` disabled; therefore the driver could not be selected.
- Explicitly enable `CONFIG_WATCHDOG=y` and `CONFIG_QCOM_WDT=y`, then verify Kconfig's resolved `.config`. Do not force `COMPILE_TEST` as a workaround.

### Kernel release suffix

- With `CONFIG_LOCALVERSION_AUTO` disabled and `LOCALVERSION` unset, `scripts/setlocalversion` may call `scm_version --short`.
- If no usable annotated/signed version tag is found, that path appends `+`.
- Export `LOCALVERSION=` (set but empty), retain SCM metadata, and verify `make kernelrelease`. Do not suppress the audit.

### Qualcomm KPSS watchdog driver and DT

- The candidate 6.16.3 driver uses KPSS offsets RST=0x04, EN=0x08, STS=0x0c, BARK=0x10, BITE=0x14 and `QCOM_WDT_ENABLE BIT(0)`.
- It calls `devm_clk_get_enabled(dev, NULL)`, so it consumes the first clock. The MSM8953 SoC DTS defines `sleep_clk` at 32768 Hz.
- The KPSS maximum tick count is `0xFFFFF`; at 32768 Hz the maximum timeout is about 31.999 seconds. A 30-second timeout is within the driver's limit.
- The driver requests only IRQ index 0 for Bark/pretimeout notification. It does not register a second Linux Bite ISR.
- The binding permits one or two KPSS interrupt entries and describes them as Bark then Bite.
- The MSM8953 SoC DTS sets `interrupt-parent = <&intc>`; its GIC node has `#interrupt-cells = <3>`.
- The mido board DTS currently has no watchdog node.
- Downstream MSM8953 Android DTS evidence maps IRQ 3 to Bark and IRQ 4 to Bite, but uses legacy flags 0. This does not prove the correct modern GIC trigger type.
- Do not add an unverified trigger flag or commit a watchdog node until the interrupt type is supported by platform evidence and the compiled DTB passes schema and cell inspection.

## Safety constraints

- Do not modify the known-good default boot entry or flash an unverified Image/DTB.
- Do not alter or discard the user's original source worktree changes.
- Do not use the rejected local qcom-wdt driver edit as the implementation baseline.
- Do not claim /dev/watchdog0 open/kick/stop as proof of hardware reset.
- Do not ask the user to repeat previous diagnostic/test sequences. Analyze preserved logs and files first.
- Hardware Bite/reset testing remains a separate user authorization gate.

## Latest captured build facts

- Result: BUILD_AND_STATIC_AUDIT=FAIL, exit code 1.
- CONFIG_WATCHDOG was not set.
- build/drivers/watchdog/qcom-wdt.o was absent.
- Image and mido DTB were generated, but are not deployable watchdog artifacts.
- Script reported phone_actions=NONE, boot_partition_modified=no, extlinux_modified=no, reboot_performed=no.
- Preserved WSL run: /home/colin/mido-wdt-repro-builds-v3/run-20261219-130441.
- Preserved report: /mnt/d/mido-debian/mido-wdt-repro-builds-v3/result-20261219-130441.txt.

## Next execution order

1. Compare the preserved local checkout's actual HEAD with the candidate `6.16.3/main` branch and record any local-only source changes without altering the working tree.
2. Prepare a disposable source/build snapshot, explicitly enable WATCHDOG and QCOM_WDT, and set LOCALVERSION='' for kernelrelease isolation.
3. Resolve the MSM8953 GIC trigger type; do not guess EDGE_RISING from examples for other SoCs.
4. Build and run the complete static audit, including DT schema/DTB inspection and artifact hashes.
5. Prepare a recovery-safe first-boot plan. Stop and notify the user only when the device must be physically involved; hardware Bite/reset remains a separately authorized experiment.
