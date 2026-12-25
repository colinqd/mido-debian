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

**Audit conclusion:** no definite mismatch has been found in the verified clock, counter arithmetic, KPSS register offsets, or IRQ registration path. The Bark failure remains an unresolved hardware-path observation, not a proven source defect. The next useful step is a targeted, read-only inspection of the live register values and effective IRQ configuration during a deliberately bounded run, after the test procedure is reviewed. Do not repeat the previous 30-second test unchanged.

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
