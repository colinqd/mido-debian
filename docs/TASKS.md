# Debian-on-mido task list and progress

Last updated: 2026-12-19 (UTC)

Target: Xiaomi Redmi Note 4X (mido), Qualcomm MSM8953, Debian 13.
Kernel baseline: `msm8953-mainline/linux` at `78b0b0eb78d0816d2859d44d02cc35eba66fe40`.

## Overall status

**BLOCKED — Qualcomm KPSS watchdog integration is not complete.**

The latest captured v3 build produced a kernel Image and mido DTB, but the final audit failed. `CONFIG_WATCHDOG` was disabled, `qcom-wdt.o` was absent, and kernel-release isolation failed. No deployable watchdog-enabled image or validated driver patch exists yet.

Progress is tracked by exit criteria, not by elapsed effort. The hardware integration milestone remains **0% complete** until the driver is built, the DTB/IRQ wiring is validated, and the controlled device validation gates pass.

## Work breakdown

| ID | Task | Status | Evidence / exit criteria |
|---|---|---|---|
| MIDO-01 | Preserve the original user source worktree and its two uncommitted changes | DONE | Original DTS and driver edits are recorded in the audit; do not reset, clean, or overwrite them. |
| MIDO-02 | Record and preserve the failed v3 build evidence | DONE | Run directory and report are retained; no phone, boot partition, extlinux, or reboot action was performed. |
| MIDO-03 | Reject the unsafe local Bark IRQ driver edit | DONE | Bit 1 is the watchdog wakeup-interrupt enable bit; do not carry this edit into a build. |
| MIDO-04 | Resolve target Kconfig prerequisites and enable watchdog core + QCOM_WDT correctly | TODO / BLOCKING | Verify the full target config and Kconfig dependency resolution; require `CONFIG_WATCHDOG` and the correct `CONFIG_QCOM_WDT` built-in/module result. Do not force `COMPILE_TEST` without evidence. |
| MIDO-05 | Fix kernel-release isolation | TODO / BLOCKING | Inspect the complete `scripts/setlocalversion` logic and snapshot SCM metadata; produce an isolated release string and pass the audit without suppressing the check. |
| MIDO-06 | Prepare an isolated, reproducible build from the pinned source | TODO | Keep the original worktree untouched; use the pinned upstream qcom-wdt driver unless a separately reviewed patch is justified. |
| MIDO-07 | Verify MSM8953 watchdog DT binding and Bark/Bite interrupt wiring | TODO / BLOCKING | Establish authoritative interrupt-parent, IRQ numbers, trigger flags, and whether both interrupt specifiers are required. |
| MIDO-08 | Build and statically audit the driver, config, DTB and artifacts | TODO | Confirm qcom-wdt object/module exists; inspect DTB interrupt properties; verify kernel release; record SHA256 hashes; all audit checks pass. |
| MIDO-09 | Controlled first-boot readiness review | NOT STARTED | Only after MIDO-04 through MIDO-08 pass; preserve the known-good default boot entry and recovery path. |
| MIDO-10 | Hardware Bark/Bite/reset validation | NOT STARTED — USER GATE | No no-kick/Bite test until the implementation passes static gates and the user explicitly authorizes a controlled test with recovery plan. |
| MIDO-11 | Release and merge the validated implementation | NOT STARTED | Publish reproducible build instructions, evidence, hashes, limitations and recovery steps; merge only after review and acceptance. |

## Current blockers

1. Watchdog support was disabled in the captured build config, so the Qualcomm watchdog driver was not compiled.
2. The v3 final audit rejected the kernel release `6.16.3-calicocat-msm8953-wdt+` as not isolated. The exact cause must be established from the full setlocalversion logic and SCM metadata.
3. MSM8953 Bark/Bite interrupt wiring and trigger configuration are not yet proven by authoritative platform evidence.
4. There is no successful hardware reset/Bite validation. The previous no-kick observation did not reset the phone; do not repeat it against the unverified image.

## Safety constraints

- Do not modify the known-good default boot entry or flash an unverified Image/DTB.
- Do not alter or discard the user's original source worktree changes.
- Do not use the rejected local qcom-wdt driver edit as the implementation baseline.
- Do not claim `/dev/watchdog0` open/kick/stop as proof of hardware reset.
- Do not ask the user to repeat the previous diagnostic/test sequence. Prefer analysis of the preserved run directory, build log and report.
- Hardware Bite/reset testing is a separate explicit user-authorization gate.

## Latest captured build facts

- Result: `BUILD_AND_STATIC_AUDIT=FAIL`, exit code 1.
- `CONFIG_WATCHDOG` was not set.
- `build/drivers/watchdog/qcom-wdt.o` was absent.
- Image and mido DTB were generated, but are not deployable watchdog artifacts.
- The script reported `phone_actions=NONE`, `boot_partition_modified=no`, `extlinux_modified=no`, and `reboot_performed=no`.
- Preserved WSL run: `/home/colin/mido-wdt-repro-builds-v3/run-20261219-130441`.
- Preserved report: `/mnt/d/mido-debian/mido-wdt-repro-builds-v3/result-20261219-130441.txt`.

## Next execution order

1. Analyze the preserved build config, Kconfig dependency chain and full setlocalversion/SCM behavior.
2. Define the corrected isolated build configuration and release-version strategy.
3. Resolve MSM8953 watchdog IRQ evidence before finalizing the DTS.
4. Rebuild in a disposable Linux-filesystem snapshot and run the full static audit.
5. Only then prepare a first-boot plan; hardware Bite/reset remains separately gated.
