# ThinkSmart 常开配置

设备端以 systemd 的五个休眠目标掩码和 [`always-awake-sleep.conf`](../deploy/systemd/drop-ins/always-awake-sleep.conf) 禁止 suspend、hibernate、hybrid-sleep 和 suspend-then-hibernate。[`always-awake-logind.conf`](../deploy/systemd/drop-ins/always-awake-logind.conf) 位于 `/etc/systemd/logind.conf.d/`，忽略空闲与睡眠键。`thinksmart-cpu-performance.service` 随系统启动，使 CPU 使用 performance 调速策略。

用户桌面的 `org.gnome.settings-daemon.plugins.power` 已将 `sleep-inactive-{ac,battery}-type`、`lid-close-{ac,battery}-action` 和 `power-button-action` 设置为 `nothing`，两个空闲超时为 0；`idle-dim`、`ambient-enabled` 和 `power-saver-profile-on-low-battery` 均为 false。`sm.puri.phosh enable-suspend` 为 false，`org.gnome.desktop.session idle-delay` 为 0。当前 NetworkManager 无线连接的 `802-11-wireless.powersave` 为 2（禁用）。

[`idle-blanker-timeout.patch`](../deploy/patches/idle-blanker-timeout.patch) 使设备的 `/usr/local/bin/idle-blanker.py` 支持 `THINKSMART_IDLE_TIMEOUT`。用户单元 `idle-blanker.service` 通过 [`always-awake-blanker.conf`](../deploy/systemd/drop-ins/always-awake-blanker.conf) 将默认超时设为 0，继续处理主动熄屏、亮屏和亮度指令。配置文件安装后通过 `systemctl --user daemon-reload` 和重启单元加载。

接近唤醒由 thinksmart-hub 直接读取 `/dev/i2c-0` 上的 VCNL4200，运行用户需属于 `i2c` 组。部署前执行 `systemctl --user disable --now vcnl4200-proximity-daemon.service`，再启动新版 thinksmart-hub。设置的「语音」页可切换「接近传感器唤醒」；`voice-settings.json` 的 `proximity_threshold` 默认 50，范围 1–65535，修改该字段后重启 thinksmart-hub 生效。回退到旧版时先停止新版，再重新启用旧守护进程。

ThinkSmart Weston 的硬件熄屏需要在已应用 timeout 和 poke 补丁的 idle-blanker.py 上应用 [`idle-blanker-powerdown.patch`](../deploy/patches/idle-blanker-powerdown.patch)，并将 [`idle-blanker-backlight.conf`](../deploy/systemd/drop-ins/idle-blanker-backlight.conf) 放入用户服务的 `idle-blanker.service.d/`。重载用户 systemd 后重启 idle-blanker。熄屏时设置 `bl_power=4` 和 `brightness=0`。触摸、按键或语音唤醒后先恢复亮度再开启背光。

设置的「硬件」页提供自动旋转、机身双击及暗夜时钟，均默认关闭。暗光阈值为 VCNL4200 原始计数，默认 20；熄屏计时继续按用户设置运行。暗夜时钟依赖 [`idle-blanker-night-clock.patch`](../deploy/patches/idle-blanker-night-clock.patch)，在硬件背光补丁后应用并重启 idle-blanker。自动旋转只变换 MyGo 面板及其触摸命中坐标，Weston 输出和投屏窗口继续使用固定方向。CPU 温度使用各核心热区中的最高当前读数。
