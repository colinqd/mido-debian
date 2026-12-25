# MSM8953 Qualcomm KPSS watchdog — engineering findings

Date: 2026-12-21 UTC
Status: CI static validation passed for the driver object, patched binding and mido DTB; generic full Image/modules rerun is queued after the final shell assertion was rebuilt to avoid pipefail/SIGPIPE. Device-config build and hardware validation remain pending.

## 1. Source baseline audit

Repository: https://github.com/msm8953-mainline/linux

The exact local source commit is `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`. GitHub resolves it successfully and returns the same commit message and date shown by the local diagnostic. The earlier claim that this SHA did not exist was a transcription error: the prior lookup omitted the `e` in the `...d9e44...` portion.

The local audit's `git diff` index records base blobs `dfaac5995` for `drivers/watchdog/qcom-wdt.c` and `9b6a23f3a` for `msm8953-xiaomi-mido.dts`. Fetching those files at the exact commit returns full blob IDs `dfaac5995c84c1f377023e6e62770c5548528a4c` and `9b6a23f3a818efd6caf2cdcd76e72b742ad172ac`, respectively. The exact SoC DTS blob is `fa3018da38691addb19e3c07275785d81ce194b5`. These matching object IDs establish that the two local edits are based on the exact pinned source. The user's two uncommitted modifications remain separate and must be preserved.

The later `6.16.3/main` branch head `867f4c8fab6754c5ad8939ec423e5fb44a88237a` is not required as a substitute and must not be used to overwrite the pinned baseline.

File blob IDs fetched from the exact pinned commit:

| File | Blob |
|---|---|
| drivers/watchdog/qcom-wdt.c | `dfaac5995c84c1f377023e6e62770c5548528a4c` |
| arch/arm64/boot/dts/qcom/msm8953.dtsi | `fa3018da38691addb19e3c07275785d81ce194b5` |
| arch/arm64/boot/dts/qcom/msm8953-xiaomi-mido.dts | `9b6a23f3a818efd6caf2cdcd76e72b742ad172ac` |
| Documentation/devicetree/bindings/watchdog/qcom-wdt.yaml | `49e2b807db0bc9d3edfc93ec41ad0df0b74ed032` |

The fetched driver at `6.16.3/main` is byte-identical by blob ID to the current repository master driver. This does not establish the contents of the user's local checkout.

## 2. Kconfig selection

The upstream watchdog Kconfig nests hardware drivers under `if WATCHDOG`. The Qualcomm driver option is:

```
config QCOM_WDT
    tristate "Qualcomm watchdog"
    depends on HAS_IOMEM
    depends on ARCH_QCOM || COMPILE_TEST
    select WATCHDOG_CORE
```

The ARM64 defconfig enables `CONFIG_ARCH_QCOM=y`. The failed v3 config had `CONFIG_WATCHDOG` disabled, so it could not build `qcom-wdt.o`.

The next build must explicitly enable `CONFIG_WATCHDOG=y` and `CONFIG_QCOM_WDT=y`, then verify the resolved `.config`. Do not force `COMPILE_TEST` as a workaround.

## 3. Kernel release suffix

The reviewed `scripts/setlocalversion` behavior explains the trailing plus:

- With `CONFIG_LOCALVERSION_AUTO` disabled and `LOCALVERSION` unset, the script can call `scm_version --short`.
- If no usable annotated/signed version tag is found, that path prints `+`.
- Setting `LOCALVERSION` in the environment, even to an empty string, suppresses that fallback plus without deleting SCM metadata or bypassing the audit.

For the isolated build, export `LOCALVERSION=` (an explicitly set empty value), retain SCM metadata, and verify the final result with `make kernelrelease`. The test release must remain distinct from the stock release.

## 4. MSM8953 watchdog hardware and driver

### Platform topology

The exact pinned SoC DTS establishes:

- `interrupt-parent = <&intc>` at the SoC root.
- GIC interrupt controller `#interrupt-cells = <3>`.
- A fixed `sleep_clk` clock at 32768 Hz.
- The mido board DTS currently has no watchdog node.

Multiple Qualcomm MSM8953 downstream Android kernel DTS sources independently show:

```dts
qcom,wdt@b017000 {
    compatible = "qcom,msm-watchdog";
    reg = <0xb017000 0x1000>;
    reg-names = "wdt-base";
    interrupts = <0 3 0>, <0 4 0>;
    qcom,bark-time = <11000>;
    qcom,pet-time = <10000>;
    qcom,ipi-ping;
    qcom,wakeup-enable;
};
```

This is strong evidence for the watchdog base address and IRQ ordering: 3 = Bark, 4 = Bite. Legacy flags value zero does not establish a modern GIC trigger type.

A November 2026 MSM8953 downstream integration series supplies the modern trigger-type evidence used by the candidate DTS: Bark SPI 3 rising-edge and Bite SPI 4 level-high, with the 32 kHz sleep clock. The candidate node passes binding validation, DTB compilation and GIC-cell decoding in CI. The downstream series is not merged into the pinned upstream baseline, and static DT validation does not prove the physical interrupt behavior on this handset; hardware acceptance remains mandatory.

### Mainline driver behavior at the exact pinned commit

The exact branch driver has these KPSS register offsets:

| Register | Offset |
|---|---:|
| WDT_RST | 0x04 |
| WDT_EN | 0x08 |
| WDT_STS | 0x0c |
| WDT_BARK_TIME | 0x10 |
| WDT_BITE_TIME | 0x14 |

The enable mask is `QCOM_WDT_ENABLE BIT(0)`. Do not use the rejected local edit's BIT(1) as a Bark interrupt enable.

Clock handling is `devm_clk_get_enabled(dev, NULL)`, which obtains the first clock rather than looking up a named clock. The SoC's 32768 Hz `sleep_clk` is therefore the candidate clock source.

The KPSS maximum tick count is `0xFFFFF`. At 32768 Hz:

```
0xFFFFF / 32768 = 31.999969... seconds
```

The driver's default 30-second timeout is within this limit. With the default one-second pretimeout, the Bark point is 29 seconds before the Bite timeout.

The driver calls `platform_get_irq_optional(pdev, 0)` and requests only IRQ index 0 for `watchdog_notify_pretimeout()`. It does not request a second Linux IRQ for Bite. Bite remains the hardware/secure reset path and must not be described as a second Linux ISR.

### Binding

The corresponding mainline `qcom-wdt.yaml` accepts one or two KPSS interrupt entries, described in order as Bark then Bite. A single Bark IRQ is schema-permitted. Whether both should be described for this platform must be decided from platform-specific evidence and schema validation, not assumption.

The exact trigger flags now have MSM8953-specific patch evidence. A Nov 4, 2026 integration patch series by Jetha Chan adds `qcom,apss-wdt-msm8953` to the binding and describes the SoC watchdog with Bark SPI 3 `IRQ_TYPE_EDGE_RISING` and Bite SPI 4 `IRQ_TYPE_LEVEL_HIGH`, clocked by `sleep_clk`. This is materially stronger than borrowing flags from unrelated Qualcomm SoCs. However, the series was found in downstream patch collections rather than verified as merged into the pinned upstream commit. Treat these flags as the best-supported candidate and retain schema/build validation plus handset verification as separate gates.

## 5. Candidate SoC-level node — CI static validation passed

The platform-specific candidate uses:

```dts
watchdog@b017000 {
    compatible = "qcom,apss-wdt-msm8953", "qcom,kpss-wdt";
    reg = <0x0b017000 0x1000>;
    interrupts = <GIC_SPI 3 IRQ_TYPE_EDGE_RISING>,
                 <GIC_SPI 4 IRQ_TYPE_LEVEL_HIGH>;
    clocks = <&sleep_clk>;
};
```

The exact pinned binding does not yet list `qcom,apss-wdt-msm8953`, so the compatible-enum patch is required in addition to the DTS node. The candidate is placed in the SoC-level `msm8953.dtsi`, not only the mido board file, because this is an MSM8953 APSS peripheral. The mainline driver requests IRQ index 0 for Bark; the second Bite entry is described by the binding but is not registered as a Linux ISR by this driver.

Two candidate patches are stored in this repository under `patches/`. Latest GitHub Actions run #59 (`50542700804`) passed patch application, driver compilation, patched binding validation, mido DTB compilation and `dt-validate` for qcom-wdt. This validates the candidate's static representation against the pinned source/schema. It does not establish that the downstream patch series is merged upstream or that the hardware interrupt/reset behavior is correct on this handset.

## 6. CI verification record

Run #59 (`50542700804`) remains the latest fully green static-validation run. The strict kernelrelease was `6.16.3-mido-kpss-ci`. The AArch64 relocatable driver object SHA-256 was `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`.

The decoded mido DTB node:

```dts
watchdog@b017000 {
    compatible = "qcom,apss-wdt-msm8953", "qcom,kpss-wdt";
    reg = <0xb017000 0x1000>;
    interrupts = <0x00 0x03 0x01 0x00 0x04 0x04>;
    clocks = <0x43>;
};
```

This corresponds to Bark SPI 3 / rising edge, Bite SPI 4 / level high, and the referenced sleep clock. The mido DTB SHA-256 is `477018156d445634b5ed0ec19f9cf3a1fba590f02614744a18ab5491bac2194b`. The command `dt-validate -s Documentation/devicetree/bindings/processed-schema.json -l qcom-wdt` succeeded.

DTC printed warnings for duplicate unit addresses on existing I2C/SPI pairs (`0x78b7000`, `0x7af5000`, `0x7af6000`) and a single-child CAMSS `ports/port@0` graph node. None referred to the watchdog node. These warnings were retained in the CI log; they were not suppressed.

CI uses a generic ARM64 defconfig configured for Qualcomm/watchdog, not the phone's original kernel configuration. It does not replace the handset-config Image/modules build or test hardware watchdog behavior.

Runs #73 (`50543413876`) and #75 (`50582894270`) passed the source, driver, binding and DTB stages and produced extensive module-link output, but failed due to malformed quoting in the final shell assertion. Run #76 (`50653538221`) returned successfully from `make Image modules`, passed the non-empty Image/vmlinux checks, and generated the nm symbol table before failing with `printf: write error: Broken pipe`. The cause was `printf ... | grep -q ...` under `set -o pipefail`: grep exited after finding the symbol, so printf received SIGPIPE. The symbol assertion was not counted as complete until Run #81 confirmed it without a pipe. A subsequent narrow edit produced malformed workflow text and Run #77 (`50711938332`) failed before any job was created. The final workflow step was rebuilt from its marker to EOF in commit `51ccabe92ef0d0f60856c4f2189df428a7c3b846`; it writes nm output to `$RUNNER_TEMP/vmlinux.nm` and greps the file directly. Run #81 (`50712129160`) then passed all 12 steps, including full generic-config `Image modules`, non-empty Image/vmlinux, exact `qcom_wdt_probe` symbol, kernelrelease `6.16.3-mido-kpss-ci`, and 1,388 modules. Image size and hashes are recorded in the status document. This closes the generic ARM64 full Image/modules CI gate only; it does not close the handset-config build or hardware gate.

## 7. Full device build input

The saved original handset config was copied on 2026-12-18 from `/boot/config-6.16.3-calicocat-msm8953+` to `D:\\mido-debian\\config-6.16.3-calicocat-msm8953+`. The recorded size is 206,597 bytes and SHA-256 is `20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a`.

The different WDT test config at `/home/colin/src/mido-commit-probe/.config` had SHA-256 `08d129a7224af157daaa5d189b396fe91b8f850f1497cfa5ad4fb9242d6079fb`; it must not be confused with the original stock config. The original file bytes are not stored in this repository/conversation file set, so they must be supplied and hash-verified before a full device-config build. Run #81 has completed using a generic defconfig and cannot replace this input.

## 8. Historical preparation archive — superseded

The two archived `mido-wdt-prep` ZIP files were inspected on 2026-12-21. They are historical preparation material, not an approved build path for the current MSM8953 candidate:

- Their DTS patch modifies `msm8953-xiaomi-mido.dts` (board-level) and uses the generic `qcom,kpss-wdt` compatible, rather than the current SoC-level `msm8953.dtsi` integration and the MSM8953-specific `qcom,apss-wdt-msm8953` compatible plus generic fallback.
- The old README deliberately omits Bark/Bite interrupt wiring because the IRQ route had not then been established. The current candidate uses the later MSM8953-specific downstream evidence for Bark SPI 3 rising-edge and Bite SPI 4 level-high. This remains a static candidate pending handset validation.
- The archive's `mido-wdt.config` is only 60 bytes and contains three watchdog Kconfig lines; it is not the handset's original configuration.
- The old build script checks out the pinned commit into a persistent `$HOME/src/linux-mido-wdt` tree and edits its working `.config`. It does not implement the current config-hash gate, disposable Linux-filesystem build snapshot, or the reviewed two-patch sequence.

Do not reuse that archived script/config/DT patch to produce a deployment kernel. Use the repository's current candidate patches and a separately verified copy of the original handset config.

## 9. References

- MSM8953 mainline repository: https://github.com/msm8953-mainline/linux
- Exact pinned source commit: https://github.com/msm8953-mainline/linux/commit/78b0b0eb78d0816d285d9e44d02cc35eba66fe40
- Qualcomm MSM8953 Android kernel DTS: https://android.googlesource.com/kernel/msm/+/refs/heads/android-msm-baiji-4.9-pie-wear-dr/arch/arm64/boot/dts/qcom/msm8953.dtsi
- Additional MSM8953 Android kernel DTS: https://android.googlesource.com/kernel/msm/+/f492c5d87df6daa7c010dd4d14a7f34da06d9757/arch/arm64/boot/dts/qcom/msm8953.dtsi
- Pinned qcom-wdt binding: https://github.com/msm8953-mainline/linux/blob/78b0b0eb78d0816d285d9e44d02cc35eba66fe40/Documentation/devicetree/bindings/watchdog/qcom-wdt.yaml
- Pinned qcom-wdt driver: https://github.com/msm8953-mainline/linux/blob/78b0b0eb78d0816d285d9e44d02cc35eba66fe40/drivers/watchdog/qcom-wdt.c
- MSM8953-specific 2026 binding patch: https://github.com/salaman/tsv-lineage/blob/bdcca37b1f1f6f4e1cf5ce8e4cd6daca2438c352/patches/kernel/mainline/msm8953-mainline/0023-dt-bindings-watchdog-qcom-wdt-add-msm8953.patch
- MSM8953-specific 2026 SoC-DTS patch: https://github.com/salaman/tsv-lineage/blob/bdcca37b1f1f6f4e1cf5ce8e4cd6daca2438c352/patches/kernel/mainline/msm8953-mainline/0024-arm64-dts-qcom-msm8953-add-the-APSS-watchdog.patch

CI run #4 compiled the exact pinned `qcom-wdt.c` as an AArch64 relocatable object and passed the existing qcom-wdt binding check. Object SHA-256: `593c776d5ad4d866f5512ff9f604736f0c649c3034f0affbceb5c0095d859552`. The expanded workflow that applies the MSM8953 candidate patches and builds/validates the mido DTB is queued as run #13 (`50459146119`). No watchdog reset or Bite behavior has been tested on the phone. A complete build with the device's actual config and a recovery-safe deployment bundle remain prerequisites.
