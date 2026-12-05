# ThinkSmart 共享记忆

语音会话使用 `~/.config/dim/voice-workspace/MEMORY.md` 保存本机长期记忆。部署新版时保留这个文件的已有内容。ACP 会话标识保存在 `~/.local/state/dim/session_id`。

Nowledge Mem 在 the memory server 上。ThinkSmart 可访问局域网地址 `192.0.2.20:14242`。`/health` 返回 200，只表示服务运行；无凭据访问 `/mcp` 返回 401。该设备目前没有配置 Nowledge Mem 凭据。远程访问需要设备获授权的 API key，以及到服务器的可信网络连接。跨不可信网络时使用 HTTPS 或加密隧道，并相应调整示例 URL。

配置共享记忆时，让实际运行 MCP 客户端的 dimcode daemon 获得 `NMEM_API_KEY`，将密钥放在设备私有的环境文件中（0600）。在语音工作区导入随附的配置模板，仅导入 `nowledge-mem` 条目，再验证工具列表。命令中的 `TEMPLATE` 替换为示例文件的设备路径。

```sh
cd ~/.config/dim/voice-workspace
dimcode mcp import TEMPLATE --source project --only nowledge-mem --yes --home ~/.local/share/dim --model-config ~/.config/dim/model.json
dimcode mcp test nowledge-mem --source project --home ~/.local/share/dim --model-config ~/.config/dim/model.json
```

取得工具列表后，在语音会话中查询一条已知的非敏感记忆，确认能读到预期内容。启用前保持示例独立于工作区的活动配置，本机记忆可独立使用。
