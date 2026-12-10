# ThinkSmart 共享记忆

语音会话使用 `~/.config/dim/voice-workspace/MEMORY.md` 保存本机长期记忆。首次部署可从随附的 [MEMORY.example.md](../configs/voice-workspace/MEMORY.example.md) 创建空白文件。部署新版时保留这个文件的已有内容。ACP 会话标识保存在 `~/.local/state/dim/session_id`。

在模板中填入 ThinkSmart 能访问的 Nowledge Mem 地址。`/health` 返回 200 表示服务在运行；访问 `/mcp` 需要设备获授权的 API key。跨不可信网络时使用 HTTPS 或加密隧道。

配置共享记忆时，让实际运行 MCP 客户端的 dimcode daemon 获得 `NMEM_API_KEY`，将密钥放在设备私有的环境文件中（0600）。在语音工作区导入随附的配置模板，仅导入 [配置模板](../configs/nowledge-mem.example.json) 的 `nowledge-mem` 条目，再验证工具列表。命令中的 `TEMPLATE` 替换为示例文件的设备路径。

```sh
cd ~/.config/dim/voice-workspace
dimcode mcp import TEMPLATE --source project --only nowledge-mem --yes --home ~/.local/share/dim --model-config ~/.config/dim/model.json
dimcode mcp test nowledge-mem --source project --home ~/.local/share/dim --model-config ~/.config/dim/model.json
```

取得工具列表后，在语音会话中查询一条已知的非敏感记忆，确认能读到预期内容。启用前保持示例独立于工作区的活动配置，本机记忆可独立使用。
