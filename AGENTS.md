# 开发约定

- 目标设备是联想 ThinkSmart View（ARM64、2 GB RAM）。在 `my-test` 构建，实机验证在 `thinksmart`。获得部署授权后再连接目标设备或重启服务。后台循环、内存缓存和界面重绘应有上限。
- `cmd/thinksmart-hub/` 是应用入口和设备集成，管理页通过 `go:embed` 随命令构建。`internal/sensors/` 只放可脱离硬件测试的传感器逻辑。`configs/` 保存模板，`deploy/` 保存 systemd 单元和补丁，`scripts/` 保存设备脚本，`docs/` 保存说明和截图。
- `dim` Agent 是对话后端。保持 `dimcode acp` 的标准输入输出协议、模型配置和会话恢复语义。唤醒、ASR、TTS、音频路由和硬件控制留在 Hub 侧。修改该边界时检查 README 的依赖说明。 [dimcode 仓库](https://github.com/arcships/dimcode)
- 音乐控制通过同一用户的 `$XDG_RUNTIME_DIR/mygo-music-voice.sock` 连接定制 MyGo Music。改动播放命令或语音暂停租约时，核对服务端协议。 [MyGo Music 语音控制分支](https://github.com/ferstar/mygo-music/tree/feat/voice-control)
- 保持 Weston 的 `dim-display`、pixman 和当前 `GSK_RENDERER=cairo` 配置。面板旋转和触摸坐标一起验证。熄屏验证 `brightness / actual_brightness / bl_power` 为 `0 / 0 / 4`，并检查触摸、接近和语音唤醒。
- AirPlay 直达硬件扬声器，启用同步时 GStreamer 保持单位增益。保留蓝牙 Hi-Fi 与语音 AEC 的切换、AVRCP 和音量 HUD。部署后核对 PipeWire、AEC 和投屏的服务状态及内核 q6asm 错误。遇到 DSP 错误先看 [watchdog 与背光说明](docs/always-awake.md)。
- 提交前扫描凭据、真实 LAN 地址、个人路径、设备配置和媒体。Git 只保存脱敏模板和经确认的文档素材。保留设备的唤醒词、设置、相册及私有配置。

## 构建和验证

从仓库根目录执行：

```sh
gofmt -l cmd internal
go mod tidy
go vet ./...
go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.4 vet .
go test ./...
python3 scripts/thinksmart-dsp-watchdog-test.py

mkdir -p out
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC=aarch64-linux-gnu-gcc \
  go build -trimpath -o out/thinksmart-hub ./cmd/thinksmart-hub
```

确认 gofmt 无输出、tidy 无意外改动，记录跳过的设备夹具测试。部署时按 [README 的部署步骤](README.md#部署到-thinksmart-view) 核对 ARM64 产物 SHA-256 和动态库，再启用 `thinksmart-hub.service`。实机验收按改动范围检查语音、投屏、音量和背光，记录本次验证触达的设备行为。
