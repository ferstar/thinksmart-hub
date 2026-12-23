# ThinkSmart Hub

面向联想 ThinkSmart View 的原生智能中枢。用 Go 和 MyGo v1.0 系列把这台 ARM64、2 GB 内存设备做成语音助手、触屏相框和局域网音箱。界面通过 Weston 运行在 1280×800 面板上。

![ThinkSmart View 横屏首页，左侧为时钟和语音控制，右侧为相册](docs/assets/home.png)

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

## dim Agent 依赖

`dim` 是对话后端，需要另外安装。 [dimcode 仓库](https://github.com/arcships/dimcode)Hub 在 PATH 中启动 `dimcode acp`，通过标准输入和输出交换 ACP JSON-RPC 消息，使用本机的 `model.json`、语音工作区和会话状态。对话回复、模型调用和 Agent 工具由 dim 处理。Hub 管理本地唤醒、ASR、TTS、界面和硬件。LAN ASR、独立 HTTP 服务、Edge TTS 和投屏接收器各自按设备部署，Hub 的 ACP 接口无需配置 HTTP 地址。

若 `dimcode` 缺失、模型配置无效或 ACP 初始化失败，Hub 会写入 `ACP init failed` 并退出，由 systemd 重试。已经运行的会话遇到 ACP 断开时，下一次需要对话的请求会尝试重连。本机快捷指令可以在会话运行期间先于后端执行。独立的 AirPlay 和 DLNA 接收器仍可运行。

## 音乐播放依赖

本机音乐与语音播歌使用基于 v0.1.26 的定制 MyGo Music。它提供播放状态、进度和播放模式，也负责语音会话期间的暂停和恢复。音乐服务与 Hub 使用同一用户运行，Hub 通过 `$XDG_RUNTIME_DIR/mygo-music-voice.sock` 发送 JSON 请求。 [MyGo Music 语音控制分支](https://github.com/ferstar/mygo-music/tree/feat/voice-control)

按该分支的说明构建和启动 `mygo-music voice serve`。上线前可以用 `mygo-music voice status` 验证 socket。语音问答、界面和投屏可以独立运行。启用在线音乐时，另行安装并配置对应的音乐插件。

## 仓库结构

| 路径 | 内容 |
| --- | --- |
| [cmd/thinksmart-hub/](cmd/thinksmart-hub/) | Go 命令、设备集成和随二进制嵌入的管理页 |
| [internal/sensors/](internal/sensors/) | 旋转、双击和暗夜时钟的纯逻辑及单元测试 |
| [configs/](configs/) | 环境、设备和语音工作区模板 |
| [deploy/systemd/](deploy/systemd/)、[deploy/patches/](deploy/patches/) | 系统与用户单元、drop-in、设备和接收器补丁 |
| [scripts/](scripts/)、[docs/](docs/) | 设备脚本、部署说明和文档截图 |

## 构建

构建机需要 Go 1.27.3 和支持 CGO 的 C 工具链。在 Ubuntu 上交叉编译 ARM64 时安装 `gcc-aarch64-linux-gnu`。依赖版本以 [go.mod](go.mod) 和 [go.sum](go.sum) 为准。

```sh
go mod tidy
go vet ./...
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.4 vet .
go test ./...

mkdir -p out
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC=aarch64-linux-gnu-gcc go build -trimpath -o out/thinksmart-hub ./cmd/thinksmart-hub
file out/thinksmart-hub
sha256sum out/thinksmart-hub
```

默认构建无需指定 LAN ASR 地址。部署时优先在设备的环境文件中设置 `DIM_ASR_URL`。需要为特定设备提供构建时默认值时，可在交叉编译命令中给 `go build` 加上 `-ldflags "-X main.deploymentLANASRURL=ws://asr.example.test:8765/ws/asr"`。运行时环境变量优先，服务器不可用时回退到本地识别。

带语音样本和 PipeWire 路由的集成用例分别读取 `DIM_WAKE_FIXTURE` 和 `DIM_BT_ROUTE_FIXTURE`，缺少对应夹具时会跳过。

### 可选的本地全双工

1. 下载 [sherpa-onnx 小型中文 Zipformer CTC 模型](https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-streaming-zipformer-small-ctc-zh-int8-2025-04-01.tar.bz2)。在 `~/.config/dim/env` 中将 `DIM_DUPLEX_DIR` 设为含 `model.int8.onnx`、`tokens.txt` 的解压目录的绝对路径。首次配置或更换模型后，重启 `thinksmart-hub.service` 加载模型。流式识别使用两个 CPU 线程。以全双工模式启动时，SenseVoice 延迟到首次使用时加载。
2. 使用配对的 WebRTC AEC 输入 `dim_aec_mic` 和输出 `dim_aec_sink`。在「设置 → 语音 → 语音识别」选择「本地全双工」。选回「局域网优先」或「仅本地」可恢复原有模式。已有配置默认沿用原模式。全双工模型缺失时已保存的全双工设置回退到本地 SenseVoice。
3. 唤醒或点「说话」后，思考和播报期间可以直接说下一句。Hub 只在会话中用 AEC 音频做流式识别，保留 384 毫秒前置音频。VAD 检出语音后，结合回声消除前后的音量和近期播报文本确认打断。单说「停」「停止」「等等」会中止回复并进入续聊，更长的指令按完整内容执行。单字、声音很轻或与播报高度重合的话可能被忽略，扬声器外的其他人声可能打断。

在开发机上将 `DIM_DUPLEX_FIXTURE` 指向上述模型包（含 `test_wavs`），`DIM_VAD_FIXTURE` 指向 `silero_vad.onnx`，执行 `go test -v ./cmd/thinksmart-hub -run Duplex -count=1`。测试使用公开样本模拟 AEC 后的残余回声和重叠语音，实机仍需核对声学回声和从开口到停声的时间。

## 部署到 ThinkSmart View

1. 准备 ARM64 Ubuntu、GTK 4.14+、Weston、PipeWire、WirePlumber 和设备麦克风桥接服务。蓝牙音箱需要 BlueZ，局域网投屏需要 Avahi 和对应接收器。设备用户需要访问 I²C、输入设备和背光接口。
2. 准备与构建版本匹配的 sherpa-onnx 动态库、KWS、VAD 和 ASR 模型，以及 `dimcode`。使用本地 TTS 或本机音乐时分别准备 Huayan 或[定制 MyGo Music](#音乐播放依赖)。模型和工具的默认路径见 [main.go](cmd/thinksmart-hub/main.go) 和 [speech.go](cmd/thinksmart-hub/speech.go)。
3. 把构建产物安装到 `/usr/local/bin/thinksmart-hub`，用 `ldd /usr/local/bin/thinksmart-hub` 检查链接。把 AEC 脚本安装到 `~/.local/libexec/dim-audio.py`。已有安装升级时保留配置、记忆和相册。
4. 按用途安装下表中的单元。投屏接收器的安装、音频参数和局域网发现见 [投屏部署说明](docs/casting.md)。

| 范围 | 单元与位置 |
| --- | --- |
| 用户服务，`~/.config/systemd/user/` | `thinksmart-hub.service`、`dim-voice-aec.service`。投屏使用 `dim-cast.target`、`dim-airplay.service` 和 `dim-dlna.service` |
| 系统服务，`/etc/systemd/system/` | [dim-weston.service](deploy/systemd/system/dim-weston.service) 和可选的 [thinksmart-dsp-watchdog.service](deploy/systemd/system/thinksmart-dsp-watchdog.service)。将 [dim-weston.ini](configs/dim-weston.ini) 安装为 `/etc/dim-weston.ini`。watchdog 的 [Python 脚本](scripts/thinksmart-dsp-watchdog.py) 装到 `/usr/local/libexec/thinksmart-dsp-watchdog.py` |
| 设备现有用户服务 | `thinksmart-mic.service` 提供麦克风。`idle-blanker.service` 处理背光电源与恢复亮度，见 [背光部署说明](docs/always-awake.md) |

Weston 和配置就绪后，以设备运行用户执行：

```sh
systemctl --user daemon-reload
systemctl --user enable --now thinksmart-hub.service
systemctl --user status thinksmart-hub.service dim-voice-aec.service
```

需要开启投屏时，可使用面板的「投屏」按钮或运行 `systemctl --user enable --now dim-cast.target`。

支持 Freedreno FD506 的设备可同时启用 Weston 和 GTK 的 GL 渲染，降低触摸和滑条延迟。安装、验证及回退步骤见 [MyGo 运行说明](docs/mygo-runtime.md)。

ThinkSmart View 的 Weston GL 会话下，AirPlay 镜像请求 1280×800、30 fps，使用 `-srgb no`，让 Qualcomm Venus 硬解的 H.264 画面以 NV12 DMA-BUF 传给 `waylandsink`。实机上的 DLNA 硬解在 H.264、H.265 片尾均出现无法自动停止的问题，因此 DLNA 服务单独选用软件解码，全屏由 Weston kiosk shell 管理。设备要求、DMA-BUF 验证和回退见 [投屏部署说明](docs/casting.md#video-decoding-on-thinksmart-view)。

## 配置参考

| 配置 | 说明 |
| --- | --- |
| [环境模板](configs/dim.env.example) → `~/.config/dim/env` | 按设备设置 `DIM_ASR_URL`、可选 HTTPS 管理地址 `DIM_ADMIN_ADDR`，以及需要覆盖的音频源和输出 |
| `~/.config/dim/model.json` | dimcode 的模型提供方与默认模型。在设备上单独配置凭据 |
| [唤醒词模板](configs/keywords.txt) → `~/.config/dim/keywords.txt` | 模型 token、发音变体和显示标签 |
| `~/.config/dim/voice-settings.json` | 界面保存的语音、熄屏、接近唤醒和传感器偏好 |
| `~/.config/dim/voice-workspace/`、`~/Pictures/` | 对话配置和相册。会话指令及空白记忆见 [configs/voice-workspace/](configs/voice-workspace/) |

可选服务参见 [LAN ASR 启动模板](configs/org.thinksmarthub.dim-asr.plist.example)、[共享记忆](docs/nowledge-mem.md) 和 [局域网管理](docs/local-utilities.md)。

## 排查

- **界面空白或无法启动**　检查 `dim-weston.service`、`WAYLAND_DISPLAY=dim-display` 和 GTK 版本。当前 Weston pixman 配置使用 `MYGO_GPU=0`、`GSK_RENDERER=cairo`，见 [MyGo 运行说明](docs/mygo-runtime.md)。应用日志在 `/tmp/thinksmart-hub.log`。
- **熄屏仍有背光或无法亮屏**　核对 `/sys/class/backlight/backlight/` 下的 `brightness`、`actual_brightness`、`bl_power`。熄屏时应为 `0 / 0 / 4`。检查 [idle-blanker 补丁和配置](docs/always-awake.md) 后，可用 `thinksmart-hub screen status` 查看请求状态。
- **声音中断或唤醒无响应**　先看实体静音状态和 PipeWire/AEC 用户服务，再用 `journalctl -k -b` 查找 `q6asm_open_write failed` 或 `DSP returned error`。已启用 watchdog 时，可通过 `journalctl -u thinksmart-dsp-watchdog.service` 确认恢复操作是否受启动保护或冷却时间限制。
- **投屏端搜不到设备**　检查 `dim-airplay.service`、`dim-dlna.service` 和 Avahi，确认发送端和接收端所在网络允许 mDNS 或 SSDP 发现。
