# MSM8953 Qualcomm KPSS watchdog — engineering findings

Date: 2026-12-19
Status: source-level analysis only; not compiled or device-validated.

## 1. Kconfig selection

The upstream watchdog Kconfig nests hardware drivers under if WATCHDOG. The Qualcomm driver option is:

    config QCOM_WDT
        tristate "Qualcomm watchdog"
        depends on HAS_IOMEM
        depends on ARCH_QCOM || COMPILE_TEST
        select WATCHDOG_CORE

The ARM64 defconfig enables CONFIG_ARCH_QCOM=y. Therefore the correct target configuration path is to enable CONFIG_WATCHDOG=y and CONFIG_QCOM_WDT=y, then verify the resolved .config. COMPILE_TEST is not a justified workaround for this target.

The failed v3 config had CONFIG_WATCHDOG disabled, so it could not build qcom-wdt.o.

## 2. Why kernelrelease ended in '+'

The reviewed upstream scripts/setlocalversion has this behavior:

- With CONFIG_LOCALVERSION_AUTO disabled, if the shell variable LOCALVERSION is unset, it invokes scm_version --short.
- scm_version --short prints '+' when it cannot find a usable annotated/signed version tag that is an ancestor of HEAD.
- If LOCALVERSION is set, even to an empty string, the fallback plus is not appended.

For the isolated build, export LOCALVERSION= (an explicitly set empty value), retain the source SCM metadata, and verify the final result with make kernelrelease. Do not edit the script, delete .git, fake tags, or weaken the isolation assertion.

## 3. MSM8953 watchdog register block and interrupts

Multiple Qualcomm MSM8953 downstream Android kernel trees independently show:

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

This is strong platform evidence for the watchdog base address and the IRQ ordering: 3 = Bark, 4 = Bite. It is not a direct copy target for mainline because the compatible and driver ABI differ.

The modern mainline binding qcom-wdt.yaml describes the KPSS interrupt entries as Bark then Bite. The modern mainline qcom-wdt.c calls platform_get_irq_optional(pdev, 0) and requests only that first IRQ for watchdog_notify_pretimeout(). It does not request a second Linux Bite IRQ. Bite must therefore not be represented as a second Linux ISR path; the second specifier is retained for binding/platform description where appropriate, while the reset path remains hardware/secure side.

The legacy MSM8953 DTS uses flags value 0. This means the legacy source does not establish an edge trigger. A modern GIC trigger type must be resolved from the platform interrupt controller behavior and device-specific evidence. Do not apply IRQ_TYPE_EDGE_RISING merely because other Qualcomm SoCs use it.

## 4. Candidate mainline node — not yet approved

The mainline node should be based on the actual pinned source's binding and clock topology. The SoC DTS currently defines a 32.768 kHz sleep_clk and a GIC interrupt parent. A candidate node would be located in the SoC or board DTS with base 0x0b017000, compatible qcom,kpss-wdt, the sleep clock, a 30-second timeout, and the two platform IRQs.

Do not commit a trigger flag or deploy this node until:
1. the exact pinned source commit is confirmed;
2. the target binding schema is checked;
3. the interrupt flag mapping is validated for this MSM8953 GIC implementation;
4. the compiled DTB is inspected to confirm the final cells.

## 5. References

- Qualcomm MSM8953 Android kernel DTS (example with IRQ 3/4): https://android.googlesource.com/kernel/msm/+/refs/heads/android-msm-baiji-4.9-pie-wear-dr/arch/arm64/boot/dts/qcom/msm8953.dtsi
- Qualcomm MSM8953 Android kernel DTS (additional tree): https://android.googlesource.com/kernel/msm/+/f492c5d87df6daa7c010dd4d14a7f34da06d9757/arch/arm64/boot/dts/qcom/msm8953.dtsi
- Mainline Qualcomm watchdog binding: https://github.com/torvalds/linux/blob/master/Documentation/devicetree/bindings/watchdog/qcom-wdt.yaml
- Mainline Qualcomm watchdog driver: https://github.com/torvalds/linux/blob/master/drivers/watchdog/qcom-wdt.c
- Mainline watchdog Kconfig: https://github.com/torvalds/linux/blob/master/drivers/watchdog/Kconfig
- Mainline kernel local version logic: https://github.com/torvalds/linux/blob/master/scripts/setlocalversion

No claim is made that these source-level findings have been compiled or tested on the phone.
