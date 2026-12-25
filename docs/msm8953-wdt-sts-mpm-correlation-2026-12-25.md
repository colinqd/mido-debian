# MSM8953 KPSS WDT_STS / MPM counter correlation — 2026-12-25

## Scope and safety

This note records the read-only handset observations made with the opt-in diagnostic kernel `6.16.3-mido-kpss-wdt-diag`. No watchdog timeout, clock, DTS, or driver behavior was changed during measurement. Every run used periodic keepalives and Magic Close; no Bark/Bite/no-feed test was performed.

## Confirmed results

- The diagnostic kernel boots on the Redmi Note 4X (MSM8953).
- The live Device Tree contains `/qcom,mpm2-sleep-counter@4a3000`.
- The driver maps the MPM counter and reports `mpm_counter_available=1`.
- MPM was independently correlated with Linux monotonic time. Across the two clean measurement epochs below it ran at 32763.80 Hz and 32764.36 Hz, consistent with the 32768-Hz nominal source (about -0.013%).
- Writing the watchdog reset register through the normal keepalive path resets the observed WDT_STS counter: PRE_FEED values 8536 and 7582 became POST_FEED values 3 and 2.

## Latest measurement

The final run sampled WDT_STS and MPM approximately every 100 ms, with one keepalive between epochs. Values below are the extracted WDT_STS bits 20:1 and the MPM counter.

| Epoch / sample | Monotonic ns | WDT counter | MPM counter |
|---|---:|---:|---:|
| E0 first | 546855062046 | 3 | 18084195 |
| E0 second | 546957783481 | 1379 | 18087561 |
| E0 pre-feed | 547857862228 | 8536 | 18117051 |
| E0 post-feed | 547858687830 | 3 | 18117078 |
| E1 first | 547961957732 | 904 | 18120462 |
| E1 pre-feed | 548855092932 | 7582 | 18149725 |
| E1 post-feed | 548855679576 | 2 | 18149744 |
| E2 final | 548959099842 | 751 | 18153132.5 |

The first E0 interval (3 to 1379) is an apparent startup transient and is excluded from the steady-window aggregate.

| Clean epoch window | Elapsed | WDT delta | WDT rate | MPM delta | MPM rate | WDT/MPM |
|---|---:|---:|---:|---:|---:|---:|
| E0 second → pre-feed | 0.900079 s | 7157 | 7951.53/s | 29490 | 32763.80/s | 0.24269 |
| E1 first → pre-feed | 0.893135 s | 6678 | 7477.03/s | 29263 | 32764.36/s | 0.22821 |

Combined across these two windows, WDT_STS advanced at approximately 7715.20 counts/s, or 0.2355 of the MPM rate.

Individual approximately 100-ms intervals vary substantially (roughly 7.0–8.8 kcounts/s after startup, with an initial 13.4-kcount/s interval). Thus a single short interval is not a reliable frequency estimate. The two epoch averages also differ by about 6.3%.

## Interpretation and limits

1. **MPM reference is validated.** Its rate agrees with the 32.768-kHz nominal clock and the monotonic clock.
2. **WDT_STS is a resettable running counter.** Its value returns to a small value after the normal WDT_RST keepalive operation. Do not calculate a rate across a keepalive boundary.
3. **WDT_STS's observed average rate is materially below 32768 Hz.** The current data is broadly in the vicinity of one quarter of MPM (0.228–0.243 in the two clean windows), but it is not sufficiently stable to assert an exact /4 divider. The data does not justify claiming a definitive 7.7-kHz hardware clock or a precise divider.
4. The driver's `clock_rate_hz=32768` is the clock framework rate used to program Bark/Bite threshold counts. It is not, by itself, a direct measurement of the internal WDT_STS counter rate.
5. The public Qualcomm vendor implementation extracts `(WDT_STS >> 1) & 0xFFFFF` and uses the configured `WDT_HZ` for its time arithmetic, but the reviewed public material does not establish the MSM8953 APSS watchdog's internal divider or fully specify the physical semantics of this status counter.

## Decision

- MPM mapping and reference measurement: **PASS**.
- Normal WDT keepalive reset behavior: **PASS**.
- Exact MSM8953 APSS WDT_STS counter frequency/divider: **UNRESOLVED**.
- Bark IRQ behavior: remains **INCONCLUSIVE** from the earlier safe test.
- No driver, DTS, WDT_HZ, or timeout change is justified by the current evidence.
- No further repeated handset sampling is recommended unless a new primary-source register specification or a clearly discriminating measurement method is found.

## References

- Pinned Linux driver: https://github.com/torvalds/linux/blob/78b0b0eb78d0816d285d9e44d02cc35eba66fe40/drivers/watchdog/qcom-wdt.c
- Qualcomm vendor watchdog driver: https://android.googlesource.com/kernel/msm/+/7b459140379bdbbd665998db1fab170ebfb269e7/drivers/soc/qcom/watchdog_v2.c
- Qualcomm MSM8953 vendor DTS: https://android.googlesource.com/kernel/msm/+/f492c5d87df6daa7c010dd4d14a7f34da06d9757/arch/arm64/boot/dts/qcom/msm8953.dtsi
