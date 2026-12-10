# ThinkSmart Hub

ThinkSmart Hub 把联想 ThinkSmart View 变成可本地唤醒的语音助手、触屏仪表盘和局域网音箱。应用以 Go 编写，界面使用 MyGo v1.0.0-beta.4，通过 Weston 在 1280×800 面板上运行。

## 架构

- Go 进程用 sherpa-onnx 做本地关键词检测和语音活动检测。语音识别可优先访问局域网 WebSocket，失败后回退到本地 SenseVoice。对话由 `dimcode acp` 处理，回复支持 Edge TTS 和本地 Huayan。
- PipeWire 处理麦克风、播放与 AEC。MyGo 负责语音状态、相册、音乐、音量和硬件设置。音乐控制通过 mygo-music 的本地 Unix socket。
- AirPlay 使用 UxPlay，DLNA 使用 GMediaRender。两个接收器和语音助手独立运行。AirPlay 的可选补丁把客户端音量同步到硬件扬声器，保留 GStreamer 单位增益。
- 用户服务控制应用、AEC 和接收器。Weston、背光控制和 DSP watchdog 由设备上的 systemd 单元管理。

## 硬件支持

| 设备 | 功能 |
| --- | --- |
| VCNL4200 | I²C 接近唤醒、ALS 暗夜时钟 |
| bma253 | 加速度计横竖屏切换、双击动作 |
| Linux thermal zones | CPU、GPU、PMIC 温度 |
| 背光与输入设备 | 硬件熄屏、触摸／按键恢复亮度、实体麦克风静音和音量反馈 |
| BlueZ、PipeWire、WirePlumber | A2DP Sink、AVRCP 绝对音量、蓝牙音频直通 |

内核需要提供对应驱动和 sysfs 接口，运行用户需要访问 I²C 和输入设备。硬件控制依赖 ThinkSmart View 的设备路径。

## 构建和检查

需要 Go 1.27.3、C 编译器和 CGO。交叉编译 Linux ARM64 时，在 Ubuntu 构建机安装 `gcc-aarch64-linux-gnu`。依赖版本由 [go.mod](go.mod) 和 [go.sum](go.sum) 固定。

```sh
go mod tidy
go vet ./...
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.4 vet .
go test -v ./...

mkdir -p out
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC=aarch64-linux-gnu-gcc \
  go build -trimpath -o out/thinksmart-hub .
file out/thinksmart-hub
sha256sum out/thinksmart-hub
```

设备以前依赖内置的局域网 ASR 地址，并且需要保持现有环境文件时，可在交叉构建命令中额外指定 `-ldflags "-X main.deploymentLANASRURL=ws://asr.example.test:8765/ws/asr"`。运行时显式配置的 `DIM_ASR_URL` 优先。通用发行二进制无需该参数。

在 Linux 构建机上运行单元测试。带语音样本或 PipeWire 路由的集成用例分别需要 `DIM_WAKE_FIXTURE` 和 `DIM_BT_ROUTE_FIXTURE`，缺少对应夹具时会跳过。

## 配置

在设备上把 [环境模板](deploy/dim.env.example) 复制到 `~/.config/dim/env`，按需取消注释并填写自己的设备地址。用受限权限保存实际环境文件和 dimcode 模型配置。

| 位置或变量 | 用途 |
| --- | --- |
| `~/.config/dim/model.json` | dimcode provider 和默认模型配置 |
| `~/.config/dim/keywords.txt` | sherpa-onnx 唤醒词与发音变体，部署模板为 [keywords.txt](deploy/keywords.txt) |
| `~/.config/dim/voice-settings.json` | 界面保存的语音、熄屏与硬件传感器偏好 |
| `~/.config/dim/voice-workspace/` | 语音 [AGENTS.md](voice-workspace/AGENTS.md) 和设备本地 `MEMORY.md` |
| `DIM_ASR_URL` | 可选局域网 ASR WebSocket 地址，留空时使用本地识别 |
| `DIM_AUDIO_SOURCE` / `DIM_AUDIO_SINK` / `DIM_WAKE_SOURCE` | AEC 输入和输出、关键词检测麦克风 |
| `DIM_ADMIN_ADDR` | 可选局域网管理站监听地址 |
| `XDG_RUNTIME_DIR` | 用户 socket 和 screen hint 的运行目录，通常由 systemd 设置 |

设备模型文件和语音、音乐外部服务需单独安装。检查 [main.go](main.go) 中的模型、工具和配置路径是否与设备布局匹配。部署时保留设备当前设置和记忆内容。可选的局域网 ASR launchd [模板](deploy/org.thinksmarthub.dim-asr.plist.example) 和 [共享记忆配置](deploy/nowledge-mem.md) 均需按环境填写。

## 部署到 ThinkSmart View

1. 准备 ARM64 Ubuntu、GTK 4.14+、Weston、PipeWire/WirePlumber、设备麦克风服务、sherpa-onnx 库及模型和 dimcode。把与构建版本匹配的 sherpa-onnx 动态库安装到设备的动态链接器搜索路径，用 `ldd` 检查缺失项。
2. 安装二进制到 `/usr/local/bin/thinksmart-hub`。将 [dim-audio.py](dim-audio.py) 安装到 `~/.local/libexec/dim-audio.py`，将 [thinksmart-hub.service](thinksmart-hub.service) 和 [dim-voice-aec.service](dim-voice-aec.service) 安装到 `~/.config/systemd/user/`。
3. 按需准备 [Weston 和 GTK](deploy/mygo-runtime.md)、[硬件熄屏](deploy/always-awake.md)、[投屏](deploy/casting.md) 和 [LAN 管理与本地功能](deploy/local-utilities.md)。`deploy/` 还包含蓝牙规则、提示模板和设备守护进程。
4. 从旧版改名时，先停用旧语音单元，再将它的本地 drop-in 复制到 `thinksmart-hub.service.d/`。确认新单元启动正常后，移除旧单元、旧 drop-in 和旧可执行文件。保留 `~/.config/dim/` 和用户相册。

5. 作为设备运行用户重新加载 systemd 用户单元，启动并检查语音服务。

```sh
systemctl --user daemon-reload
systemctl --user enable --now thinksmart-hub.service
systemctl --user status thinksmart-hub.service dim-voice-aec.service
tail -n 80 /tmp/thinksmart-hub.log
```
