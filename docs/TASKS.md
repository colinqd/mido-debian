# Debian-on-mido task list and progress

Last updated: 2026-12-19 (UTC)

Target: Xiaomi Redmi Note 4X (mido), Qualcomm MSM8953, Debian 13.
Intended kernel baseline recorded from the user's prior build: msm8953-mainline/linux at 78b0b0eb78d0816d2859d44d02cc35eba66fe40. This exact commit ref could not be resolved through the repository API during this pass; confirm it from the preserved local checkout before producing a patch against that baseline.

## Overall status

**BLOCKED — Qualcomm KPSS watchdog integration is not complete or deployable.**

New source review has clarified the Kconfig path and the kernel-release suffix behavior. MSM8953 downstream Android device trees consistently identify watchdog IRQ numbers 3 (Bark) and 4 (Bite), with legacy interrupt flags set to zero. The trigger type is still not established for the modern GIC binding. No kernel build or device validation has been performed in this pass.

## Work breakdown

| ID | Task | Status | Evidence / exit criteria |
|---|---|---|---|
| MIDO-01 | Preserve original user source worktree and its two uncommitted changes | DONE | Original DTS and driver edits are recorded; do not reset, clean, or overwrite. |
| MIDO-02 | Preserve failed v3 build evidence | DONE | Run directory/report retained; phone, boot partition, extlinux and reboot untouched. |
| MIDO-03 | Reject unsafe local Bark IRQ driver edit | DONE | Bit 1 is not a generic Bark IRQ enable; do not carry the local driver edit forward. |
| MIDO-04 | Correct target watchdog Kconfig | ANALYSIS COMPLETE; BUILD PENDING | ARM64 defconfig enables CONFIG_ARCH_QCOM; QCOM_WDT depends on HAS_IOMEM and ARCH_QCOM || COMPILE_TEST, and selects WATCHDOG_CORE. The failed .config had WATCHDOG disabled. Correct target fragment should explicitly enable WATCHDOG=y and QCOM_WDT=y, then verify the resolved .config. Do not enable COMPILE_TEST as a workaround. |
| MIDO-05 | Fix kernel-release isolation | ROOT CAUSE IDENTIFIED; BUILD PENDING | scripts/setlocalversion appends '+' when CONFIG_LOCALVERSION_AUTO is disabled and the LOCALVERSION environment variable is unset, if no usable annotated tag is found. Explicitly set LOCALVERSION to the empty string for the isolated build (or use a validated annotated-tag strategy), then verify make kernelrelease; do not suppress the audit. |
| MIDO-06 | Confirm exact source baseline and prepare isolated reproducible build | BLOCKED | The recorded commit SHA was not resolvable through GitHub API in this pass. Confirm the exact commit from the preserved local checkout. Keep original worktree untouched and use the pinned upstream qcom-wdt.c. |
| MIDO-07 | Verify MSM8953 watchdog DT and Bark/Bite IRQ wiring | PARTIALLY RESOLVED | Multiple MSM8953 Android kernel trees use base 0x0b017000, IRQ 3 and IRQ 4, in that order, with legacy flags 0. Modern binding describes KPSS entries as Bark then Bite. Modern trigger type/translation is not proven; do not blindly set EDGE_RISING. |
| MIDO-08 | Build and statically audit driver, config, DTB and artifacts | NOT STARTED | Require qcom-wdt.o, resolved .config, correct DTB IRQ cells, kernelrelease isolation, hashes and passing static checks. |
| MIDO-09 | Controlled first-boot readiness review | NOT STARTED | Only after MIDO-04 through MIDO-08 pass; retain known-good default boot entry and recovery route. |
| MIDO-10 | Hardware Bark/Bite/reset validation | NOT STARTED — USER GATE | No no-kick/Bite test until static gates pass and a controlled experiment is explicitly authorized. Notify user at this stage. |
| MIDO-11 | Release and merge validated implementation | NOT STARTED | Publish reproducible build instructions, evidence, hashes, limitations and recovery steps; merge only after review/acceptance. |

## Newly verified engineering findings

### Kconfig

- drivers/watchdog/Kconfig places QCOM_WDT inside if WATCHDOG.
- QCOM_WDT depends on HAS_IOMEM and ARCH_QCOM || COMPILE_TEST, and selects WATCHDOG_CORE.
- The current ARM64 defconfig enables CONFIG_ARCH_QCOM=y.
- The failed build's .config had CONFIG_WATCHDOG disabled; therefore the driver could not be selected. The next config must explicitly enable the watchdog menu and QCOM driver, then validate the resolved config. There is no evidence to justify forcing COMPILE_TEST.

### Kernel release suffix

The reviewed scripts/setlocalversion logic explains the trailing plus:

- When CONFIG_LOCALVERSION_AUTO is disabled and LOCALVERSION is unset, the script calls scm_version --short.
- If no usable annotated tag is found, that function prints '+'.
- Setting LOCALVERSION in the environment, even to an empty string, suppresses that fallback plus without deleting SCM metadata or bypassing the audit.
- The next build must verify the actual output with make kernelrelease and ensure the test release remains distinct from the stock release.

### MSM8953 watchdog DT

- Multiple Qualcomm MSM8953 Android kernel DTS sources independently use watchdog base 0xb017000, IRQ 3 and IRQ 4, in that order, with legacy flags 0.
- The modern mainline qcom-wdt.yaml binding describes KPSS watchdog interrupt entries as Bark then Bite.
- The modern upstream qcom-wdt.c obtains optional IRQ index 0 and uses it for the Bark/pretimeout ISR; it does not request a second Linux IRQ for Bite. Bite remains a hardware/secure reset path and must not be described as Linux ISR handling.
- Legacy flags value zero does not prove an edge trigger. The modern GIC trigger type remains unresolved; do not substitute EDGE_RISING based only on examples for other SoCs.
- The mido SoC DTS already defines the interrupt parent as the GIC and defines a 32.768 kHz sleep clock. The candidate node can use that clock, but must be validated against the exact pinned tree and schema before adoption.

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

1. Resolve the exact pinned source commit from the preserved local checkout; do not guess a replacement SHA.
2. Prepare a disposable source/build snapshot, explicitly enable WATCHDOG and QCOM_WDT, and set LOCALVERSION='' for kernelrelease isolation.
3. Reconcile the modern GIC interrupt trigger with MSM8953 platform evidence; keep IRQ 3/4 ordering and flags conservative until proven.
4. Build and run the complete static audit, including DT schema/DTB inspection and artifact hashes.
5. Prepare a recovery-safe first-boot plan. Stop and notify the user only when the device must be physically involved; hardware Bite/reset remains a separately authorized experiment.
