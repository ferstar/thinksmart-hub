# ThinkSmart Hub

面向联想 ThinkSmart View 的原生智能中枢。用 Go 和 MyGo v1.0 系列把这台 ARM64、2 GB 内存设备做成语音助手、触屏相框和局域网音箱。界面通过 Weston 运行在 1280×800 面板上。

## 功能

- **语音助手**　用「小智小智」唤醒。麦克风流式采集，VAD 断句后用 SenseVoice 在本地识别，也可优先走局域网 ASR。支持连续对话、打断回复，并在语音会话期间暂停本机音乐。
- **原生界面**　纯色背景、自适应相册和全屏查看。顶部状态栏提供亮度和音量快捷浮层，音量变动弹出 HUD。开启自动旋转后，横竖屏布局和触摸坐标一起切换，Weston 输出方向保持固定。
- **音频与投屏**　蓝牙 A2DP Sink 支持 Hi-Fi 直通和 AVRCP 绝对音量同步，播放空闲后回到语音 AEC 状态。支持 AirPlay 镜像和音频，以及 DLNA 媒体渲染。AirPlay 发送端可单向同步设备扬声器的音量和静音。[UxPlay 音量同步分支](https://github.com/ferstar/UxPlay/tree/feat/pulse-volume-sync)
- **传感器与背光**　硬件熄屏写入 `bl_power=4`。VCNL4200 支持接近唤醒和 ALS 暗夜时钟，bma253 支持横竖屏切换和可配置的机身双击动作。硬件设置页显示 CPU、GPU、PMIC 温度。

## 架构与音频路由

`thinksmart-hub` 管理语音会话、界面和传感器。sherpa-onnx 在设备上做唤醒、VAD 和本地识别，`dimcode acp` 处理对话，Edge TTS 或本地 Huayan 负责回复。音频经 PipeWire 和 WirePlumber 调度，mygo-music 通过本地 Unix socket 接收播放控制。

| 音频来源 | 默认路由 |
| --- | --- |
| 本机语音、提示音、DLNA | `dim_aec_sink` → 硬件扬声器。语音通过 `dim_aec_mic` 采集回声消除后的音频 |
| 蓝牙 A2DP | 播放期间可直通硬件扬声器。语音交互时走 AEC，蓝牙播放空闲一段时间后退出直通 |
| AirPlay | UxPlay 经缓冲的 PulseAudio 兼容接口直达硬件扬声器。启用同步时由扬声器控制增益，GStreamer 保持单位增益 |

## 仓库结构

| 路径 | 内容 |
| --- | --- |
| 根目录 `*.go` | 语音、界面、音频控制和硬件逻辑 |
| [thinksmart-hub.service](thinksmart-hub.service)、[dim-voice-aec.service](dim-voice-aec.service)、[dim-audio.py](dim-audio.py) | 主程序与 AEC 用户服务及音频脚本 |
| [deploy/](deploy/) | 投屏和 Weston 单元、设备规则、背光补丁、配置模板和部署说明 |
| [voice-workspace/](voice-workspace/) | 会话指令和本机记忆模板 |

## 构建

构建机需要 Go 1.27.3 和支持 CGO 的 C 工具链。在 Ubuntu 上交叉编译 ARM64 时安装 `gcc-aarch64-linux-gnu`。依赖版本以 [go.mod](go.mod) 和 [go.sum](go.sum) 为准。

```sh
go mod tidy
go vet ./...
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.4 vet .
go test ./...

mkdir -p out
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC=aarch64-linux-gnu-gcc go build -trimpath -o out/thinksmart-hub .
file out/thinksmart-hub
sha256sum out/thinksmart-hub
```

默认构建无需指定 LAN ASR 地址。部署时优先在设备的环境文件中设置 `DIM_ASR_URL`。需要为特定设备提供构建时默认值时，可在交叉编译命令中给 `go build` 加上 `-ldflags "-X main.deploymentLANASRURL=ws://asr.example.test:8765/ws/asr"`。运行时环境变量优先，服务器不可用时回退到本地识别。

带语音样本和 PipeWire 路由的集成用例分别读取 `DIM_WAKE_FIXTURE` 和 `DIM_BT_ROUTE_FIXTURE`，缺少对应夹具时会跳过。

## 部署到 ThinkSmart View

1. 准备 ARM64 Ubuntu、GTK 4.14+、Weston、PipeWire、WirePlumber 和设备麦克风桥接服务。蓝牙音箱需要 BlueZ，局域网投屏需要 Avahi 和对应接收器。设备用户需要访问 I²C、输入设备和背光接口。
2. 准备与构建版本匹配的 sherpa-onnx 动态库、KWS、VAD 和 ASR 模型，以及 `dimcode`。使用本地 TTS 或本机音乐时分别准备 Huayan 或 mygo-music。模型和工具的默认路径见 [main.go](main.go) 和 [speech.go](speech.go)。
3. 把构建产物安装到 `/usr/local/bin/thinksmart-hub`，用 `ldd /usr/local/bin/thinksmart-hub` 检查链接。把 AEC 脚本安装到 `~/.local/libexec/dim-audio.py`。已有安装升级时保留配置、记忆和相册。
4. 按用途安装下表中的单元。投屏接收器的安装、音频参数和局域网发现见 [投屏部署说明](deploy/casting.md)。

| 范围 | 单元与位置 |
| --- | --- |
| 用户服务，`~/.config/systemd/user/` | `thinksmart-hub.service`、`dim-voice-aec.service`。投屏使用 `dim-cast.target`、`dim-airplay.service` 和 `dim-dlna.service` |
| 系统服务，`/etc/systemd/system/` | [dim-weston.service](deploy/dim-weston.service) 和可选的 [thinksmart-dsp-watchdog.service](deploy/thinksmart-dsp-watchdog.service)。将 [dim-weston.ini](deploy/dim-weston.ini) 安装为 `/etc/dim-weston.ini`。watchdog 的 [Python 脚本](deploy/thinksmart-dsp-watchdog.py) 装到 `/usr/local/libexec/thinksmart-dsp-watchdog.py` |
| 设备现有用户服务 | `thinksmart-mic.service` 提供麦克风。`idle-blanker.service` 处理背光电源与恢复亮度，见 [背光部署说明](deploy/always-awake.md) |

Weston 和配置就绪后，以设备运行用户执行：

```sh
systemctl --user daemon-reload
systemctl --user enable --now thinksmart-hub.service
systemctl --user status thinksmart-hub.service dim-voice-aec.service
```

需要开启投屏时，可使用面板的「投屏」按钮或运行 `systemctl --user enable --now dim-cast.target`。

## 配置参考

| 配置 | 说明 |
| --- | --- |
| [环境模板](deploy/dim.env.example) → `~/.config/dim/env` | 按设备设置 `DIM_ASR_URL`、可选 HTTPS 管理地址 `DIM_ADMIN_ADDR`，以及需要覆盖的音频源和输出 |
| `~/.config/dim/model.json` | dimcode 的模型提供方与默认模型。在设备上单独配置凭据 |
| [唤醒词模板](deploy/keywords.txt) → `~/.config/dim/keywords.txt` | 模型 token、发音变体和显示标签 |
| `~/.config/dim/voice-settings.json` | 界面保存的语音、熄屏、接近唤醒和传感器偏好 |
| `~/.config/dim/voice-workspace/`、`~/Pictures/` | 对话配置和相册。会话指令及空白记忆见 [voice-workspace/](voice-workspace/) |

可选服务参见 [LAN ASR 启动模板](deploy/org.thinksmarthub.dim-asr.plist.example)、[共享记忆](deploy/nowledge-mem.md) 和 [局域网管理](deploy/local-utilities.md)。

## 排查

- **界面空白或无法启动**　检查 `dim-weston.service`、`WAYLAND_DISPLAY=dim-display` 和 GTK 版本。当前 Weston pixman 配置使用 `MYGO_GPU=0`、`GSK_RENDERER=cairo`，见 [MyGo 运行说明](deploy/mygo-runtime.md)。应用日志在 `/tmp/thinksmart-hub.log`。
- **熄屏仍有背光或无法亮屏**　核对 `/sys/class/backlight/backlight/` 下的 `brightness`、`actual_brightness`、`bl_power`。熄屏时应为 `0 / 0 / 4`。检查 [idle-blanker 补丁和配置](deploy/always-awake.md) 后，可用 `thinksmart-hub screen status` 查看请求状态。
- **声音中断或唤醒无响应**　先看实体静音状态和 PipeWire/AEC 用户服务，再用 `journalctl -k -b` 查找 `q6asm_open_write failed` 或 `DSP returned error`。已启用 watchdog 时，可通过 `journalctl -u thinksmart-dsp-watchdog.service` 确认恢复操作是否受启动保护或冷却时间限制。
- **投屏端搜不到设备**　检查 `dim-airplay.service`、`dim-dlna.service` 和 Avahi，确认发送端和接收端所在网络允许 mDNS 或 SSDP 发现。
