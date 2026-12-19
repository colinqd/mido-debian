# Debian-on-mido task list and progress

Last updated: 2026-12-20 (UTC)

Target: Xiaomi Redmi Note 4X (mido), Qualcomm MSM8953, Debian 13.

## Overall status

**BLOCKED — Qualcomm KPSS watchdog integration is not complete or deployable.** The source baseline is now confirmed: local `HEAD` is `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`, and the local `git diff` index blob IDs for the unmodified base versions of `drivers/watchdog/qcom-wdt.c` and `arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dts` match the blobs fetched from that exact GitHub commit. The earlier “commit not found” conclusion was caused by a transcription error in the SHA. The `6.16.3/main` head is a later candidate branch tip and is not needed as a replacement baseline.

The exact pinned source already contains Qualcomm watchdog Bark pretimeout support; no driver rewrite is justified. The board DTS does not yet instantiate the watchdog. A November 2026 MSM8953-specific patch series provides the platform candidate for Bark/Bite trigger types and clock wiring; its adapted binding/DTS patches now pass application and the binding-schema check, while the mido DTB build target still needs correction.

## Work breakdown

| ID | Task | Status | Evidence / exit criteria |
|---|---|---|---|
| MIDO-01 | Preserve original user source worktree and its two uncommitted changes | DONE | Original DTS and driver edits are recorded; do not reset, clean, or overwrite. |
| MIDO-02 | Preserve failed v3 build evidence | DONE | Run directory/report retained; phone, boot partition, extlinux and reboot untouched. |
| MIDO-03 | Reject unsafe local Bark IRQ driver edit | DONE | Bit 1 is not a generic Bark IRQ enable; do not carry the local driver edit forward. |
| MIDO-04 | Correct target watchdog Kconfig | CI BUILD PASS | GitHub Actions run #4 verified ARCH_QCOM=y, WATCHDOG=y and QCOM_WDT=y after olddefconfig; qcom-wdt.o compiled successfully. Device-specific config remains to be built separately. |
| MIDO-05 | Fix kernel-release isolation | CI PASS | Runs #42/#43 (`50542332225`, `50542337508`) passed the synchronized auto.conf checks and the strict exact kernelrelease assertion `6.16.3-mido-kpss-ci`. |
| MIDO-06 | Establish exact source baseline | DONE | Exact local HEAD `78b0b0eb78d0816d285d9e44d02cc35eba66fe40` resolves in GitHub; the local base blob IDs for the unmodified qcom-wdt driver and mido board DTS match the blobs at that commit. User changes remain uncommitted and preserved. |
| MIDO-07 | Verify MSM8953 watchdog DT and Bark/Bite IRQ wiring | BINDING CHECK PASS; DTB PENDING | The adapted binding compatible patch passes `dt_binding_check`; the DTB compilation was not reached because the workflow passed a full path to Kbuild's `%.dtb` target, causing a duplicated path. The platform candidate remains unverified on the handset. |
| MIDO-08 | Build and statically audit driver, config, DTB and artifacts | DRIVER + RELEASE + BINDING CI PASS; DTB TARGET FIX PUSHED | Runs #42/#43 (`50542332225`, `50542337508`) pass patch application, Kconfig, strict kernelrelease, ARM64 qcom-wdt.o compilation, and qcom-wdt binding validation. They fail at the DTB step because the workflow used `arch/arm64/boot/dts/qcom/<name>.dtb` as the make target; top-level Kbuild's `%.dtb` rule prefixes `arch/arm64/boot/dts` itself. Commit `bb304673fe813101d0b0a999f2627a4f980afda6` first removed the duplicated full path, but basename-only omits the vendor subdirectory. Commit `79814373e7960567d643193102d54425a4c8f86c` now targets `qcom/msm8953-xiaomi-mido.dtb`, allowing top-level Kbuild to prepend the DT tree path exactly once; new CI pending. |
| MIDO-09 | Controlled first-boot readiness review | NOT STARTED | Only after MIDO-04 through MIDO-08 pass; retain known-good default boot entry and recovery route. |
| MIDO-10 | Hardware Bark/Bite/reset validation | NOT STARTED — USER GATE | No no-kick/Bite test until static gates pass and a controlled experiment is ready. Notify user at this stage. |
| MIDO-11 | Release and merge validated implementation | NOT STARTED | Publish reproducible build instructions, evidence, hashes, limitations and recovery steps; merge only after review/acceptance. |

## Newly verified engineering findings

### CI runs #29, #39, #42/#43 — 2026-12-19/20

- Run `50459414249` checked out audit commit `84f12305689c2eadb8fd2a4975c024503a289052`.
- Both patches applied successfully using paths relative to the kernel directory; this resolves the earlier CI path error.
- `.config` assertions passed: `CONFIG_ARCH_QCOM=y`, `CONFIG_WATCHDOG=y`, `CONFIG_QCOM_WDT=y`, `CONFIG_LOCALVERSION="-mido-kpss-ci"`, and `CONFIG_LOCALVERSION_AUTO` disabled.
- The release check nevertheless returned `6.16.3-g78b0b0eb78d0-dirty`. The subsequent inspection of `scripts/setlocalversion` shows that `kernelrelease` reads `include/config/auto.conf`; checking `.config` alone does not prove that the synchronized Kconfig output reflects the new setting.
- Run #39 (`50542211992`) proved `syncconfig` succeeds and showed `include/config/auto.conf` serializes `CONFIG_LOCALVERSION` without quotes. Commit `8bc2ea8fdf507a1e447a4fca81c3d4ca7ae96377` corrected the assertion. Runs #42/#43 then passed the exact kernelrelease check, compiled `qcom-wdt.o` (SHA-256 `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`), and passed `dt_binding_check` for the patched `qcom-wdt.yaml`.
- Runs #42/#43 failed at the DTB make target, not at DTS or schema validation: the full `arch/arm64/boot/dts/qcom/...` path was passed to the top-level `%.dtb` target, which prepends the DT tree path again. Commit `bb304673fe813101d0b0a999f2627a4f980afda6` removed the duplicated full output path, but using only the basename would omit the `qcom/` subdirectory. The latest commit `79814373e7960567d643193102d54425a4c8f86c` now targets `qcom/msm8953-xiaomi-mido.dtb`; Kbuild then prepends `arch/arm64/boot/dts/` once. The next CI run must confirm this target. No deployable kernel/image artifact exists.


### Exact source repository and pinned commit

- Repository: https://github.com/msm8953-mainline/linux (public).
- Exact local HEAD from the preserved diagnostic: `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`; GitHub resolves this commit successfully.
- Commit message/date match the local diagnostic: `squash! arm64: dts: qcom: msm8953: Add device tree for Billion Capture+`, 2025-08-30.
- The local `git diff` records base blob prefixes `dfaac5995` for `drivers/watchdog/qcom-wdt.c` and `9b6a23f3a` for `msm8953-xiaomi-mido.dts`. GitHub fetched at the exact pinned commit returns the corresponding full blob IDs `dfaac5995c84c1f377023e6e62770c5548528a4c` and `9b6a23f3a818efd6caf2cdcd76e72b742ad172ac`. The SoC DTS blob is `fa3018da38691addb19e3c07275785d81ce194b5`.
- This confirms the exact source baseline; the user's two local modifications are separate uncommitted diffs and must be preserved.
- The later `6.16.3/main` branch tip `867f4c8fab6754c5ad8939ec423e5fb44a88237a` is not the baseline and must not be substituted.
- The pinned source files have these blob IDs:
  - `drivers/watchdog/qcom-wdt.c`: `dfaac5995c84c1f377023e6e62770c5548528a4c`
  - `arch/arm64/boot/dts/qcom/msm8953.dtsi`: `fa3018da38691addb19e3c07275785d81ce194b5`
  - `arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dts`: `9b6a23f3a818efd6caf2cdcd76e72b742ad172ac`
  - `Documentation/devicetree/bindings/watchdog/qcom-wdt.yaml`: `49e2b807db0bc9d3edfc93ec41ad0df0b74ed032`
- The candidate branch's qcom-wdt.c matches the currently fetched repository master driver blob. This does not prove that the user's local custom tree has no other source changes.
- The exact base is now established. Preserve both uncommitted local files and build only from a disposable snapshot.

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

## Remote CI preparation

- Added `.github/workflows/kpss-watchdog-source-audit.yml` on the audit branch (commit `c885f1d6e0a41dde3bd3ce2ca301557b77f2c337`).
- The workflow pins `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`, verifies the exact HEAD, enables `ARCH_QCOM`, `WATCHDOG` and `QCOM_WDT`, sets a unique local version, compiles `drivers/watchdog/qcom-wdt.o`, and runs `dt_binding_check` for the Qualcomm watchdog binding.
- GitHub Actions run #4 (`50458974856`) is currently in progress. Runner setup and dependency installation have passed; source fetch is still running. No compile or schema result is available yet. The workflow checks the upstream driver and binding only; it does not include the unapproved mido watchdog DT node or prove hardware behavior.

## Latest captured build facts

- Result: BUILD_AND_STATIC_AUDIT=FAIL, exit code 1.
- CONFIG_WATCHDOG was not set.
- build/drivers/watchdog/qcom-wdt.o was absent.
- Image and mido DTB were generated, but are not deployable watchdog artifacts.
- Script reported phone_actions=NONE, boot_partition_modified=no, extlinux_modified=no, reboot_performed=no.
- Preserved WSL run: /home/colin/mido-wdt-repro-builds-v3/run-20261219-130441.
- Preserved report: /mnt/d/mido-debian/mido-wdt-repro-builds-v3/result-20261219-130441.txt.

## Next execution order

1. Use the exact pinned commit `78b0b0eb78d0816d285d9e44d02cc35eba66fe40` in a disposable source/build snapshot; archive but do not apply the unsafe local driver diff.
2. Explicitly enable WATCHDOG and QCOM_WDT, set LOCALVERSION='' for kernelrelease isolation, and run a CI compile/static audit.
3. Resolve the MSM8953 GIC trigger type; do not guess EDGE_RISING from examples for other SoCs.
4. Build and statically audit the candidate DTB only after trigger semantics are supported; inspect final cells and hashes.
5. Prepare a recovery-safe first-boot plan. Stop and notify the user only when the device must be physically involved; hardware Bite/reset remains a separately authorized experiment.
