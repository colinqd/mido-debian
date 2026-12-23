# Debian-on-mido task list and progress

Last updated: 2026-12-23 (UTC)

Target: Xiaomi Redmi Note 4X (mido), Qualcomm MSM8953, Debian 13.

## Overall status

**DRIVER + DT STATIC VALIDATION PASS; GENERIC ARM64 IMAGE/MODULES CI PASS; ORIGINAL HANDSET-CONFIG BUILD AND HARDWARE VALIDATION PENDING.** The source baseline is now confirmed:

The exact pinned source already contains Qualcomm watchdog Bark pretimeout support; no driver rewrite is justified. The board DTS does not yet instantiate the watchdog in the unmodified baseline. The adapted MSM8953 SoC-level binding/DTS patches now apply cleanly, compile into the mido DTB, and pass the patched binding schema plus dt-validate. These are CI/static results only; the node and hardware have not been tested on the handset.

## Work breakdown

| ID | Task | Status | Evidence / exit criteria |
|---|---|---|---|
| MIDO-01 | Preserve original user source worktree and its two uncommitted changes | DONE | Original DTS and driver edits are recorded; do not reset, clean, or overwrite. |
| MIDO-02 | Preserve failed v3 build evidence | DONE | Run directory/report retained; phone, boot partition, extlinux and reboot untouched. |
| MIDO-03 | Reject unsafe local Bark IRQ driver edit | DONE | Bit 1 is not a generic Bark IRQ enable; do not carry the local driver edit forward. |
| MIDO-04 | Correct target watchdog Kconfig | CI BUILD PASS | GitHub Actions run #4 verified ARCH_QCOM=y, WATCHDOG=y and QCOM_WDT=y after olddefconfig; qcom-wdt.o compiled successfully. Device-specific config remains to be built separately. |
| MIDO-05 | Fix kernel-release isolation | CI PASS | Runs #42/#43 (`50542332225`, `50542337508`) passed the synchronized auto.conf checks and the strict exact kernelrelease assertion `6.16.3-mido-kpss-ci`. |
| MIDO-06 | Establish exact source baseline | DONE | Exact local HEAD `78b0b0eb78d0816d285d9e44d02cc35eba66fe40` resolves in GitHub; the local base blob IDs for the unmodified qcom-wdt driver and mido board DTS match the blobs at that commit. User changes remain uncommitted and preserved. |
| MIDO-07 | Verify MSM8953 watchdog DT and Bark/Bite IRQ wiring | CI STATIC PASS; DEVICE PENDING | Run #59 (`50542700804`) successfully built the mido DTB and passed `dt_binding_check` plus `dt-validate`. Decoded node confirms compatible `qcom,apss-wdt-msm8953`, reg `0xb017000/0x1000`, Bark SPI 3 edge-rising, Bite SPI 4 level-high and sleep-clock phandle. Hardware trigger/reset behavior remains unverified. |
| MIDO-08 | Build and statically audit driver, config, DTB and artifacts | DRIVER + DTB + GENERIC IMAGE/MODULES CI PASS | Run #59 (`50542700804`) passed source fetch, patches, Kconfig, strict `6.16.3-mido-kpss-ci` release, AArch64 qcom-wdt.o, binding validation, mido DTB build and `dt-validate`. Driver object SHA-256 `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`; DTB SHA-256 `477018156d445634b5ed0ec19f9cf3a1fba590f02614744a18ab5491bac2194b`. Run #73/#75 failed on malformed final shell quoting. Run #76 (`50653538221`) completed `make Image modules`, passed Image/vmlinux non-empty checks and generated the nm table, then failed because `printf | grep -q` triggered SIGPIPE under `pipefail`. Run #81 subsequently confirmed the symbol assertion successfully. Run #77 (`50711938332`) failed before job creation after a malformed workflow text edit. Workflow was rebuilt cleanly in commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`: nm output now goes to a temporary file and grep reads it directly. Local `bash -n` and simulated symbol assertion pass. Run #81 (`50712129160`, workflow commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`) completed successfully across all 12 steps. It passed Image/vmlinux existence, `qcom_wdt_probe` symbol, exact kernelrelease `6.16.3-mido-kpss-ci`, and produced 1,388 `.ko` files. Image size 48,523,776 bytes; Image SHA-256 `a965f550fdc32a2ef6621f26cf89d7505d03305cc3e1977c5a517816a2b03b82`; vmlinux SHA-256 `ecd06041e21b4d23965fb777f3af1b64f6240475b3693490590a6ecb3bcb2b67`. Generic ARM64 full Image/modules CI is now PASS. This run uses CI defconfig and is not a handset deployment build. Full handset-config build remains separate. |
| MIDO-09 | Full handset-config Image/modules build and controlled first-boot readiness | BLOCKED — ORIGINAL DEVICE CONFIG BYTES REQUIRED; BUILD SCRIPT PREPARED | The original saved config is recorded as `D:\\mido-debian\\config-6.16.3-calicocat-msm8953+` (206,597 bytes, SHA-256 `20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a`), but its bytes are not present in the repo or accessible conversation files. A 2026-12-21 retrieval audit checked Library metadata and both saved mido preparation ZIPs; neither contains the original file. Added `scripts/build-mido-watchdog-kernel.sh`: it verifies the exact config size/hash and pinned clean source commit, refuses dirty source/output directories, applies the two reviewed patches only to a disposable clone, builds in a separate `O=` directory, verifies resolved Kconfig and kernelrelease, exports empty `LOCALVERSION` for every Kbuild stage, links Image/modules/DTBs, checks `qcom_wdt_probe`, and emits hashes. The script performs no deployment. Its syntax/CI check passed in GitHub Actions Run #83 (`51259709713`); all job steps succeeded. This does not replace the missing handset-config build. The workflow now watches `scripts/**`, runs `bash -n` on this script, asserts `CONFIG_MODULES=y`, and exports empty `LOCALVERSION` for the full CI build. Do not substitute the later WDT-test `.config` or CI defconfig. After the original file is supplied and hash-verified, execute the script in a disposable Linux-filesystem tree, then audit recovery and the alternate boot entry while keeping default `Debian` untouched. |
| MIDO-10 | Hardware Bark/Bite/reset validation | NOT STARTED — USER GATE | No no-kick/Bite test until static gates pass and a controlled experiment is ready. Notify user at this stage. |
| MIDO-11 | Release and merge validated implementation | NOT STARTED | Publish reproducible build instructions, evidence, hashes, limitations and recovery steps; merge only after review/acceptance. |

## Newly verified engineering findings

### CI runs #29, #39, #42/#43, #52/#59 — 2026-12-19/20

- Run #29 (`50459414249`) successfully applied both candidate patches and selected the watchdog Kconfig, but the initial release-isolation check failed.
- Run #39 (`50542211992`) proved `syncconfig` succeeds and showed that `include/config/auto.conf` serializes `CONFIG_LOCALVERSION` without quotes. The workflow assertion was corrected to match the actual generated format.
- Runs #42/#43 (`50542332225` / `50542337508`) passed the exact `kernelrelease=6.16.3-mido-kpss-ci` check, compiled `qcom-wdt.o` (SHA-256 `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`), and passed `dt_binding_check`. Their only failure was a Kbuild DTB target path issue.
- The final target uses `qcom/msm8953-xiaomi-mido.dtb`; top-level Kbuild adds `arch/arm64/boot/dts/` itself. Latest branch run #59 (`50542700804`, HEAD `74a4b011be8559cd7379ca066c4b7aea77c8fb33`) completed successfully across all steps.
- Run #59 verified the decoded DT node:
  ```dts
  watchdog@b017000 {
      compatible = "qcom,apss-wdt-msm8953", "qcom,kpss-wdt";
      reg = <0xb017000 0x1000>;
      interrupts = <0x00 0x03 0x01 0x00 0x04 0x04>;
      clocks = <0x43>;
  };
  ```
  The GIC cells decode to SPI 3 / edge-rising for Bark and SPI 4 / level-high for Bite. The clock phandle resolves to the SoC `sleep_clk`.
- `dt-validate -s Documentation/devicetree/bindings/processed-schema.json -l qcom-wdt` returned success for the compiled mido DTB. DTB SHA-256: `477018156d445634b5ed0ec19f9cf3a1fba590f02614744a18ab5491bac2194b`.
- DTC printed warnings for several existing duplicate I2C/SPI unit addresses and a single-child CAMSS graph node. No warning referenced the new watchdog node, and schema validation succeeded. Record these warnings; do not silently suppress them.
- The passing workflow uses a CI defconfig and compiles one driver object plus the mido DTB. It is not a full handset kernel build and does not provide a deployable Image/modules/config bundle. No phone-side test or boot action was performed.

### Guarded handset-config build script

The prepared script is `scripts/build-mido-watchdog-kernel.sh`. After the original config file is made available and its SHA-256 matches the recorded value, the intended invocation is:

```bash
JOBS=2 CROSS_COMPILE=aarch64-linux-gnu- \
  bash scripts/build-mido-watchdog-kernel.sh \
  /path/to/config-6.16.3-calicocat-msm8953+ \
  /path/to/clean-pinned-kernel-clone \
  /home/colin/mido-wdt-target-build
```

The kernel clone must be clean and at the pinned commit; the script applies the candidate patches to that clone and uses a separate output directory. Do not pass the user's modified worktree. The output directory must be empty. The script exports an empty `LOCALVERSION` for all Kbuild stages, writes a build manifest and effective-config diff, and performs no device-side action. A CI `bash -n` assertion is still pending.

### Original handset config required for the final build

The prior device/Windows transcript records the original config being copied from the phone's `/boot/config-6.16.3-calicocat-msm8953+` to `D:\\mido-debian\\config-6.16.3-calicocat-msm8953+`. The captured file size is 206,597 bytes and its SHA-256 is `20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a`.

A separate later WDT test worktree config at `/home/colin/src/mido-commit-probe/.config` had SHA-256 `08d129a7224af157daaa5d189b396fe91b8f850f1497cfa5ad4fb9242d6079fb` and included `CONFIG_WATCHDOG=y` / `CONFIG_QCOM_WDT=y`; it is not the original stock config and must not be silently substituted.

The original config file bytes are not present in this repository or the current conversation's files. A hash or selected config lines cannot reconstruct the 206 KB file. The final target-specific build requires the exact original file, verified against the recorded SHA-256, copied into a disposable build output. No full device Image/modules build should be claimed until this is done.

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

- The exact pinned `drivers/watchdog/Kconfig` places `QCOM_WDT` inside `if WATCHDOG`; it depends on `HAS_IOMEM` and `ARCH_QCOM || COMPILE_TEST`, and selects `WATCHDOG_CORE`.
- The ARM64 target must resolve `CONFIG_ARCH_QCOM=y`, `CONFIG_WATCHDOG=y`, `CONFIG_WATCHDOG_CORE=y`, `CONFIG_QCOM_WDT=y`, `CONFIG_OF=y`, `CONFIG_COMMON_CLK=y`, `CONFIG_WATCHDOG_HANDLE_BOOT_ENABLED=y`, and `CONFIG_MODULES=y`. `HAS_IOMEM` is an architecture capability, not a workaround to force manually. Do not force `COMPILE_TEST` on the handset. CI Run #82 (`51247218078`) passed all 12 steps, including strengthened Kconfig checks and generic Image/modules linking. Run #83 (`51259709713`) passed all 15 job steps, including the handset script syntax check and generic Image/modules linking.
- The driver uses Device Tree matching and the common clock framework (`devm_clk_get_enabled`), so the target audit must also verify `CONFIG_OF=y` and `CONFIG_COMMON_CLK=y` after `olddefconfig`; do not silently force unrelated platform symbols if the handset baseline does not resolve them.
- Build `QCOM_WDT` as `=y` for the controlled first boot, so watchdog support is present in the kernel image and does not depend on loading a module from the root filesystem. Confirm `CONFIG_WATCHDOG_CORE=y` after Kconfig resolution.
- `CONFIG_WATCHDOG_HANDLE_BOOT_ENABLED` defaults to `y` under `WATCHDOG`; retain and verify this behavior so a watchdog already enabled by firmware is serviced during userspace startup. Do not enable `CONFIG_WATCHDOG_NOWAYOUT` as part of this integration: it changes stop/close semantics and is not required for probe or reset validation.
- The failed v3 `.config` had `CONFIG_WATCHDOG` disabled; therefore the driver could not be selected. Explicitly enable the three target symbols above, run `olddefconfig`, and assert the resolved values in the generated config. Do not assume a `scripts/config` request succeeded without checking the final `.config` and `include/config/auto.conf`.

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
- The unmodified mido board DTS had no watchdog node; the candidate patch adds it at the MSM8953 SoC level.
- A November 2026 MSM8953 downstream integration series explicitly identifies Bark as SPI 3 / rising-edge and Bite as SPI 4 / level-high, with the 32 kHz sleep clock. The candidate DTS adopts those trigger types. This is stronger platform evidence than the legacy Android DTS (which records IRQ numbers but uses legacy flags 0), but it is still downstream evidence rather than an upstream-merged specification.
- The candidate node now passes patched binding validation, DTB compilation, and decoded GIC-cell inspection in CI. This validates the encoded representation, not the electrical/interrupt behavior on the handset; real Bark/Bite behavior remains a hardware acceptance item.

## Safety constraints

- Do not modify the known-good default boot entry or flash an unverified Image/DTB.
- Do not alter or discard the user's original source worktree changes.
- Do not use the rejected local qcom-wdt driver edit as the implementation baseline.
- Do not claim /dev/watchdog0 open/kick/stop as proof of hardware reset.
- Do not ask the user to repeat previous diagnostic/test sequences. Analyze preserved logs and files first.
- Hardware Bite/reset testing remains a separate user authorization gate.

## Remote CI

- Workflow: `.github/workflows/kpss-watchdog-source-audit.yml`.
- Run #59 (`50542700804`) passed the driver/binding/DTB static-validation stages. Run #76 completed `make Image modules` but its final symbol assertion failed due to `printf | grep -q` SIGPIPE under `pipefail`; Run #77 failed before creating a job because a narrow workflow edit malformed the YAML. The final step was rebuilt in commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`. Run #81 (`50712129160`) subsequently passed all 12 steps, including full generic-config Image/modules linking and symbol verification.
- The workflow runs on pushes to `docs/qualcomm-kpss-watchdog-audit` when the workflow file, `patches/**`, or `scripts/**` files change, or by manual dispatch. Documentation-only commits do not trigger a build. `cancel-in-progress: true` prevents overlapping runs on the same branch.
- CI compiles the pinned watchdog object and mido DTB using a CI defconfig; the exact checks and hashes are recorded above.
- Runs #73/#75 failed due to malformed quoting in the final shell block. Run #76 reached the qcom_wdt_probe symbol check after module linking, then failed because `printf | grep -q` triggered SIGPIPE under `pipefail`. Run #77 failed before job creation because a narrow workflow edit left the YAML malformed. The final workflow step was rebuilt cleanly in commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`, using a temporary nm-output file to avoid a pipe. Run #81 (`50712129160`) passed all 12 steps, verified `qcom_wdt_probe`, and completed generic-config Image/modules linking. Run #82 (`51247218078`) also passed all 12 steps after adding explicit watchdog dependency checks, including `CONFIG_WATCHDOG_CORE=y`, `CONFIG_OF=y`, `CONFIG_COMMON_CLK=y`, `CONFIG_WATCHDOG_HANDLE_BOOT_ENABLED=y`, and `CONFIG_WATCHDOG_NOWAYOUT` disabled. Generic CI still uses defconfig and cannot replace the original handset config or validate runtime reset.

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
3. Preserve the handset's actual running kernel configuration and confirm it corresponds to the pinned source/required options.
4. In a disposable Linux-filesystem worktree, build the full kernel Image and modules using the actual device config plus only the reviewed watchdog config/DT patches; do not alter the original worktree or D: source artifacts.
5. Audit Image, DTB, modules, kernelrelease, hashes, boot-size constraints and rollback path before considering a test boot. Keep the known-good default Debian entry unchanged.
6. Notify the user only when a recovery-safe one-time alternate boot experiment is genuinely ready. Hardware Bite/reset validation remains a separate explicit user gate.
