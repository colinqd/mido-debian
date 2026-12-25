# Debian on Redmi Note 4X (mido)

This repository tracks Debian/Linux bring-up and Qualcomm KPSS watchdog integration for the Xiaomi Redmi Note 4X (`mido`), based on Qualcomm MSM8953 / Snapdragon 625.

## Current handset status — 2026-12-25

The dedicated sysfs-enabled kernel has been booted successfully on the handset:

- Running kernel: `6.16.3-mido-kpss-wdt-sysfs`.
- Platform device: `/sys/bus/platform/devices/b017000.watchdog`.
- Bound driver: `qcom_wdt`.
- Watchdog nodes: `/dev/watchdog`, `/dev/watchdog0`, and `/sys/class/watchdog/watchdog0`.
- Wi-Fi and SSH remain operational.
- The known-good fallback kernel remains installed. The extlinux default was restored to the older `Debian-Mido-KPSS-WDT` entry after the sysfs-kernel boot check; no further reboot is required for the current running kernel.

## Handset test results

### Phase 1 — hardware start, keepalive, and Magic Close: PASS

A userspace test opened `/dev/watchdog0`, sent eight keepalive writes, and closed the device using the Magic Close character. The kernel reported the watchdog active while feeding and inactive after close.

This verifies the basic hardware watchdog start, ping, and stop path on the handset.

### Phase 2 — Bark pretimeout IRQ: INCONCLUSIVE

The Bark IRQ is registered as IRQ 44 (`wdt_bark`), mapped to GIC hardware IRQ 35, with edge trigger configuration. The test allowed the 30-second watchdog to approach its 29-second Bark point, but the IRQ counter remained zero before the safety deadline. A final keepalive and Magic Close stopped the watchdog cleanly.

This does **not** establish that the watchdog Bite/reset path is broken. It does mean the actual Bark event has not yet been demonstrated on this handset. No repeated timeout test or no-feed/Bite test is authorized by this audit.

## Static source and device-tree audit

The audit uses the pinned Linux source commit `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`.

- The live device-tree clock phandle resolves to `/clocks/sleep-clk`, a `fixed-clock` at **32768 Hz**.
- The KPSS register layout used by `qcom-wdt.c` is RST `0x4`, EN `0x8`, STS `0xc`, BARK_TIME `0x10`, and BITE_TIME `0x14`; these fit within the watchdog MMIO resource.
- With timeout 30 seconds and pretimeout 1 second, the driver computes Bark count `29 × 32768 = 950272` and Bite count `30 × 32768 = 983040`. Both fit the KPSS 20-bit counter limit (`0xFFFFF`).
- The driver requests interrupt index 0 as `wdt_bark`. It passes no hard-coded trigger flags, allowing the interrupt controller's device-tree trigger configuration to apply. The live IRQ is reported as edge-triggered.
- The ISR calls `watchdog_notify_pretimeout()`. The source path is present and the IRQ handler is registered, but the physical Bark interrupt has not been observed.
- The sysfs `status=0x8000` value is the `WDIOF_PRETIMEOUT` capability flag. In this pinned kernel, the watchdog core adds this flag when `CONFIG_WATCHDOG_HRTIMER_PRETIMEOUT` is enabled. It is not evidence that a pretimeout event fired or that the watchdog is active. Since this Qualcomm driver advertises native pretimeout support, the core's hrtimer fallback is cancelled for this device.

### Follow-up audit — vendor implementation and WDT_STS semantics

A further comparison was made against Qualcomm's MSM8953 vendor kernel sources:

- The vendor MSM8953 device tree describes the same APSS watchdog block at `0xb017000`, with Bark on GIC SPI 3 and Bite on SPI 4. It configures an 11-second Bark interval, a 10-second pet interval, IPI ping, and the `qcom,wakeup-enable` property.
- The vendor `watchdog_v2.c` uses the same KPSS register offsets. Its status-counter helper reads `(WDT_STS >> 1) & 0xFFFFF`; its boot-status fallback checks bit 0. This is consistent with treating bits 20:1 as the running counter and bit 0 as an expired-status flag in that implementation. `WDT_STS` is therefore not a Bark-IRQ event counter.
- The vendor driver requests the Bark IRQ with rising-edge trigger semantics. Its enable-register bit 1 is set only when the separate `qcom,wakeup-enable` property is present; it is not the ordinary Bark interrupt enable.
- The upstream fix `a4f3407c41605d14f09e490045d0609990cd5d94` explicitly documents bit 1 as a wakeup-interrupt control, not a Bark enable. It also records that setting it as part of Bark support can prevent pretimeout notification and/or watchdog Bite. The pinned mainline driver correctly enables only bit 0. Do not add bit 1 as a speculative fix.
- The exact public integration patch has been recovered: Jetha Chan's `[PATCH 206/206] arm64: dts: qcom: msm8953: add the APSS watchdog`, dated 2026-11-04, in [salaman/tsv-lineage](https://github.com/salaman/tsv-lineage/blob/774d94258b9556d51c25b72d5330ee59de8f4f46/patches/kernel/mainline/msm8953-mainline/0024-arm64-dts-qcom-msm8953-add-the-APSS-watchdog.patch). It specifies Bark SPI 3 rising-edge, Bite SPI 4 level-high, and the 32 kHz sleep clock. The repository's `0002-arm64-dts-qcom-msm8953-add-apss-watchdog.patch` reproduces this DTS hunk. The values match the live watchdog node already observed on the handset.

### Device-tree provenance correction

The pinned upstream files `msm8953.dtsi`, `msm8953-xiaomi-mido.dts`, and `msm8953-xiaomi-common.dtsi` at commit `78b0b0eb78d0816d285d9e44d02cc35eba66fe40` do **not** contain a `watchdog@b017000` node. However, the deployed DTB and the handset's live device tree do contain that node with the previously verified compatible, register range, interrupts, and clock.

Therefore, the watchdog node was supplied by the build-time DTS patch `0002-arm64-dts-qcom-msm8953-add-apss-watchdog.patch`, not by the pinned upstream board DTS or an overlay. Its content has now been matched to Jetha Chan's public November 2026 integration patch cited above. The original worktree's modified `msm8953.dtsi` and binding YAML remain user changes and must be preserved; do not overwrite or silently fold them into another worktree.

**Audit conclusion:** the Bark trigger type, GIC mapping, clock, counter arithmetic, and generic driver IRQ registration path have no demonstrated mismatch. Vendor sources confirm the register model and the distinction between wakeup bit 1 and normal Bark handling. The Bark failure remains an unresolved hardware-path observation, not a proven source defect. Do not change the driver or add enable bits without new evidence.

## Safety and recovery

- Do not run a no-feed/Bite test or deliberately force a reset without a separate explicit decision.
- Do not change the extlinux default, flash another image, or reboot as part of this static audit.
- Preserve the original source worktree and the user's two uncommitted changes.
- Keep the known-good fallback boot entry available.
- The current sysfs kernel has already booted successfully; no rebuild or redeployment is justified unless a concrete source/configuration defect is identified.

## Build provenance

- Kernel source commit: `78b0b0eb78d0816d285d9e44d02cc35eba66fe40`.
- Kernel release: `6.16.3-mido-kpss-wdt-sysfs`.
- Original handset config SHA-256: `20dc3c722a9cc807aa6bbf9897e8117123b74620e37843a4840e73c456cedb4a`.
- The original config's raw contents are not committed.

## Source references

- [Pinned mainline qcom-wdt.c](https://github.com/torvalds/linux/blob/78b0b0eb78d0816d285d9e44d02cc35eba66fe40/drivers/watchdog/qcom-wdt.c)
- [Qualcomm MSM8953 vendor device tree](https://android.googlesource.com/kernel/msm/+/f492c5d87df6daa7c010dd4d14a7f34da06d9757/arch/arm64/boot/dts/qcom/msm8953.dtsi)
- [Qualcomm vendor watchdog_v2.c](https://android.googlesource.com/kernel/msm/+/7b459140379bdbbd665998db1fab170ebfb269e7/drivers/soc/qcom/watchdog_v2.c)
- [Upstream removal of incorrect WDT enable bit usage](https://github.com/torvalds/linux/commit/a4f3407c41605d14f09e490045d0609990cd5d94)
- [MSM8953 mainline APSS watchdog DTS patch](https://github.com/salaman/tsv-lineage/blob/774d94258b9556d51c25b72d5330ee59de8f4f46/patches/kernel/mainline/msm8953-mainline/0024-arm64-dts-qcom-msm8953-add-the-APSS-watchdog.patch)

### Follow-up audit — original vendor Bark handler versus mainline

A direct line-by-line review of Qualcomm's MSM8953 vendor `watchdog_v2.c` clarifies the behavioral difference between the legacy vendor watchdog and the mainline KPSS watchdog:

- The vendor driver requests a non-per-CPU Bark IRQ with `IRQF_TRIGGER_RISING`. The current mainline driver requests the first DT interrupt with flags 0, so the IRQ domain applies the DT rising-edge type. The handset reports the resulting IRQ as Edge. These trigger configurations are equivalent for this Bark line.
- The vendor driver programs Bark and Bite thresholds before enabling the watchdog, then writes the reset register. Mainline first disables and resets the block, programs both thresholds, and enables it. Both paths configure the timer before the final enable; no ordering defect is established by this comparison.
- The vendor Bark ISR logs the event and immediately calls `msm_trigger_wdog_bite()`. That helper rewrites Bite time to 1 tick, resets the counter, waits, and enters a permanent loop. It is a crash/recovery policy, **not** a safe Bark diagnostic handler and must not be copied into the mainline driver.
- The vendor driver's `qcom,wakeup-enable` property controls whether it sets WDT_EN bit 1. This is a separate wakeup/suspend behavior. It does not establish that bit 1 is required for normal Bark delivery. Keep the upstream mainline behavior (WDT_EN bit 0 only); do not add bit 1 to this device as an experiment.
- The vendor source's `WDT_STS` counter sampling confirms that the register exposes a running count in bits 20:1, while bit 0 is used as the expired/boot-status flag. It does not provide a latched Bark-event flag that could replace IRQ observation.
- The vendor driver also has an old `TCSR_WDT_CFG` constant, but the inspected source does not use it in the Bark setup path. There is no evidence to add a speculative TCSR write to the mainline driver.

**Result:** the vendor implementation confirms the rising-edge Bark trigger and the general timer programming model, but does not reveal a missing Bark enable step in the mainline driver. No driver or DTS change is justified yet. The remaining discriminating evidence would be a safe, read-only observation of the live KPSS counter and control/timer registers while the watchdog is active, correlated with the IRQ count. The existing userspace sysfs status files do not expose those hardware register values. This would require a deliberately designed diagnostic path; do not use raw `/dev/mem` access or run another no-feed/Bite test.

### Phase 3 — read-only hardware diagnostic instrumentation prepared

A separate opt-in patch, `0003-watchdog-qcom-add-read-only-kpss-debugfs.patch`, has been added for a diagnostic kernel build:

- It exposes `WDT_EN`, `WDT_STS`, `WDT_BARK_TIME`, and `WDT_BITE_TIME` through a root-only debugfs file.
- The file is read-only (`0400`); the implementation uses `readl()` only. It does not write watchdog registers, change timeout values, alter IRQ handling, or feed/stop the watchdog.
- `WDT_STS` is sampled once per read and printed raw, with the vendor-documented bits 20:1 counter extraction and bit 0 shown separately. The other register reads are not an atomic hardware snapshot.
- The entry is expected at `/sys/kernel/debug/b017000.watchdog/registers` when debugfs is mounted.

The existing build script now has an opt-in diagnostic mode. On a clean pinned kernel clone and the original verified config, use:

```bash
MIDO_WDT_DIAGNOSTICS=1 scripts/build-mido-watchdog-kernel.sh ORIGINAL_CONFIG CLEAN_KERNEL_CLONE EMPTY_OUTPUT_DIR
```

This selects the distinct release `6.16.3-mido-kpss-wdt-diag`, enables `CONFIG_DEBUG_FS`, and applies patch 0003 after the existing binding and DTS patches. The default mode remains the previously tested `6.16.3-mido-kpss-wdt-sysfs` build.

**Important status:** the diagnostic patch and build mode are committed but have not yet been compiled or tested. No diagnostic kernel has been installed or booted. Do not deploy it until a clean build succeeds and the patch is reviewed against the compiler output. The handset's currently running kernel and boot configuration remain untouched.



### Follow-up audit — live clock phandle and counter-rate discrepancy (2026-12-25)

The diagnostic kernel was subsequently built, installed, and booted on the handset. Its root-only read-only debugfs register view is available at `/sys/kernel/debug/b017000.watchdog/registers`. The earlier statement above that the diagnostic patch had not yet been compiled or booted is superseded by this follow-up.

Live device-tree inspection confirms:

- `/soc@0/watchdog@b017000/compatible`: `qcom,apss-wdt-msm8953`, `qcom,kpss-wdt`.
- The watchdog `clocks` property contains phandle `0x43`.
- `/clocks/sleep-clk` has the same phandle `0x43`, `compatible = "fixed-clock"`, `clock-frequency = <32768>`, and `#clock-cells = <0>`.
- The clock framework reports `sleep-clk` enabled and prepared, with consumer `b017000.watchdog`, at 32768 Hz.

This proves the live DT phandle association and the rate declared to Linux. It does **not** independently measure the physical clock signal at the watchdog block: `fixed-clock` is a declaration, not a hardware frequency counter.

A safe userspace test opened `/dev/watchdog0`, sampled the read-only `WDT_STS` register six times over approximately 2.52 seconds, then stopped the watchdog with Magic Close. The vendor-documented counter field (bits 20:1) increased by 4515 counts, or approximately **1791.72 counts/s**. `WDT_EN` remained enabled during sampling, Bark/Bite thresholds remained 950272/983040, and the Bark IRQ count remained zero. The watchdog was cleanly stopped; no reset occurred.

The Qualcomm vendor implementation reads the same `(WDT_STS >> 1) & 0xFFFFF` field and uses `WDT_HZ=32765` as its conversion basis. However, the original MSM8953 vendor DTS watchdog node at `0xb017000` does not declare a `clocks` property. The later mainline integration patch adds `clocks = <&sleep_clk>`, but its commit message is not independent silicon-level evidence for the physical clock path.

**Current finding:** the live software clock declaration is 32768 Hz, while the measured WDT_STS field slope is about 1792 counts/s. The discrepancy is unresolved. Do not change the clock rate, watchdog driver, DT clock assignment, or enable bits based on this measurement alone. Do not run a no-feed/Bite test. Further work remains a static audit of the MSM8953 APSS watchdog clock path and register semantics; any additional handset test must remain short, read-only, and guarantee a final safe feed/Magic Close.


### Follow-up audit — mainline clock contract and evidence boundary (2026-12-25)

The pinned mainline driver at `78b0b0eb78d0816d285d9e44d02cc35eba66fe40` was checked directly:

- `qcom_wdt_probe()` obtains an enabled clock with `devm_clk_get_enabled(dev, NULL)`, then assigns `wdt->rate = clk_get_rate(clk)`.
- `qcom_wdt_start()` programs Bark and Bite counts as seconds multiplied by that rate. There is no additional software divider or counter-rate calibration in this driver path.
- The driver validates that the reported rate is nonzero and within the hardware counter limit. That check validates the framework value and register range; it does not measure the watchdog's physical input clock.
- The MSM8953 vendor DTS still provides no clock property for its APSS watchdog node. The mainline `clocks = <&sleep_clk>` association is therefore a later integration choice, not corroboration from the vendor DTS.
- The public MSM8953 material reviewed so far identifies a 32.768 kHz Sleep Clock and mentions watchdog/sleep-timer functionality at a high level, but does not establish the APSS watchdog's internal clock mux, divider, or the physical source feeding the `WDT_STS` counter.

**Evidence boundary:** the software path is now understood: the mainline driver trusts the DT-provided clock rate and uses it directly. The hardware path remains undocumented by the public sources located in this audit. The measured ~1791.72 counts/s therefore cannot yet be attributed to an internal divider, a different physical clock source, or a counter semantic difference. No rate, DTS, or driver change is justified. Do not perform a no-feed/Bite test or use raw physical-memory access.

Source references:
- [Pinned mainline qcom-wdt.c — clock acquisition and threshold programming](https://github.com/torvalds/linux/blob/78b0b0eb78d0816d285d9e44d02cc35eba66fe40/drivers/watchdog/qcom-wdt.c)
- [Qualcomm MSM8953 vendor DTS — watchdog node without a clocks property](https://android.googlesource.com/kernel/msm/+/f492c5d87df6daa7c010dd4d14a7f34da06d9757/arch/arm64/boot/dts/qcom/msm8953.dtsi)

### Follow-up audit — vendor watchdog clock assumption and handset-family boot evidence (2026-12-25)

The next source comparison adds platform-family evidence, but does not close the physical clock-path question:

- Qualcomm's downstream `drivers/soc/qcom/watchdog_v2.c` source explicitly documents the default `WDT_HZ = 32765`. The value is a driver parameter and is used to convert the configured Bark interval into watchdog ticks; it is not obtained by measuring the APSS watchdog clock.
- The same downstream driver reads the live count as `(WDT0_STS >> 1) & 0xFFFFF`, then compares it with values calculated using `WDT_HZ`. No calibration routine or divider discovery is present in the reviewed implementation.
- Multiple Qualcomm MSM8953 vendor DTS revisions (including Android 7.1 and later 4.9 branches) describe the APSS watchdog at `0xb017000` with Bark SPI 3 and Bite SPI 4, and omit a `clocks` property. This is consistent across the vendor DTS snapshots reviewed; it does not identify the physical clock source.
- A publicly archived Xiaomi Redmi Note 4 boot log shows the downstream platform driver probing `b017000.qcom,wdt`, reporting `wdog absent resource not present`, and then `MSM Watchdog Initialized`. This is useful evidence that the legacy APSS watchdog driver was active on a Redmi Note 4 / MSM8953-family software image. It does not expose the hardware input frequency or prove the counter slope on this handset.
- The MSM8953 LK source inspected in this pass calls `pm8x41_clear_pmic_watchdog()` in its download-mode path. That operation concerns the PMIC watchdog and is not evidence of APSS watchdog clock setup; it must not be conflated with the timer at `0xb017000`.

**Updated interpretation:** 32765 Hz is confirmed as the legacy Qualcomm driver's nominal conversion constant, not as an independently verified MSM8953 APSS watchdog clock measurement. The handset's measured `WDT_STS` slope (~1791.72 counts/s) remains inconsistent with that nominal value and with the mainline DT-declared 32768 Hz. Public sources reviewed still do not document the APSS watchdog clock mux, divider, or physical input path. No divider ratio can be inferred safely from the current evidence.

Source references:
- [Qualcomm downstream watchdog_v2.c — WDT_HZ default and WDT_STS sampling](https://android.googlesource.com/kernel/msm/%2B/d209fb080e80ce60163f807f3ef561dacc620859/drivers/soc/qcom/watchdog_v2.c)
- [MSM8953 vendor DTS snapshot — APSS watchdog node](https://android.googlesource.com/kernel/msm/%2B/f492c5d87df6daa7c010dd4d14a7f34da06d9757/arch/arm64/boot/dts/qcom/msm8953.dtsi)
- [Redmi Note 4 archived boot log — legacy MSM watchdog initialized](https://github.com/pytorch/cpuinfo/blob/main/test/dmesg/xiaomi-redmi-note-4.log)
- [MSM8953 LK target initialization source — PMIC watchdog call context](https://github.com/fxsheep/lk4edl/blob/57014f4e30144c284cf951cd3ebcb171cd6d8ff9/target/msm8953/init.c)

No handset action is required. Keep the driver, DTS, clock rate, and enable bits unchanged; do not run a no-feed/Bite test or use raw physical-memory access.

### Follow-up audit — watchdog clock parameter provenance and related Qualcomm KPSS bindings (2026-12-25)

This pass found two additional useful pieces of context:

- In Qualcomm downstream `watchdog_v2.c`, `WDT_HZ` is explicitly exposed as a writable-at-boot module parameter (`watchdog_v2.WDT_HZ=<clock val in HZ>`), with a default of 32765. The driver uses this value to calculate Bark/Bite thresholds and to estimate remaining ticks from `WDT0_STS`; it does not query a clock provider or calibrate the hardware counter. This confirms that 32765 is a software-supplied timing assumption in this driver family.
- A Qualcomm IPQ40xx KPSS watchdog Device Tree example binds the watchdog to a GCC sleep-clock source. This is useful precedent that a KPSS watchdog integration can use a sleep-clock input, and is consistent with the MSM8953 community patch's sleep-clock choice. It is not direct evidence of the MSM8953 silicon's APSS watchdog clock routing.
- The MSM8953 Device Specification gives the external sleep-clock nominal frequency as 32.768 kHz (period 30.518 us). This verifies the oscillator specification, not the frequency arriving at the APSS watchdog counter input.

**Evidence boundary remains unchanged:** the device's live DT phandle resolves to a 32768 Hz fixed-clock declaration, but the observed `WDT_STS` counter slope is about 1791.72 counts/s. Neither the legacy driver's configurable `WDT_HZ`, the IPQ40xx precedent, nor the oscillator specification explains that discrepancy. There is still no direct MSM8953 register-level documentation for the APSS watchdog clock mux/divider or a silicon measurement of its input.

Do not change `WDT_HZ`, the mainline clock rate, DTS, or driver based on this evidence. Do not perform no-feed/Bite tests or raw physical-memory reads.

Additional references:
- [Qualcomm downstream watchdog_v2.c — WDT_HZ module parameter and threshold use](https://android.googlesource.com/kernel/msm/%2B/03c2d42aa4bc362578b3824a81583638e2e23151/drivers/soc/qcom/watchdog_v2.c)
- [Qualcomm IPQ40xx KPSS watchdog Device Tree example — GCC sleep-clock binding](https://wiki.dreamrunner.org/public_html/Embedded-System/Qcom-ipq40xx/ipq40xx-device-tree-overview.html)
- [MSM8953 Device Specification — Sleep-clock timing parameters](https://file.elecfans.com/web2/M00/0A/DF/pYYBAGD7uHOABTBQAA96XdA1FDw057.pdf#page=74)
