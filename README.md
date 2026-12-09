# 灵符对弈 (`lingfuduiyi-server-battle`) 独立多人实时卡牌战斗服

零第三方 Go 依赖的独立权威战斗服，支持 **1–5 人弹性开战**（单人秒开秘境 / 1–5 人联机共斗 6 大秘境首领 / 1v1 实时 PvP 对弈 / 2–5 人论道擂台桌），内置 RFC 6455 WebSocket（WSS/WS）+ CORS、HMAC-SHA256 签名建房与 3 次退避重试结算回调、断线安全重连、空闲房间回收，以及 **拟人化双脑 PvE 策略引擎（快脑效用 AI + 可选异步慢脑免费 LLM）**。

## 拟人化双脑 PvE AI（无需行为树）

- **快脑（本地确定性引擎，`< 1ms`、零外网依赖、100% 兜底）**：
  - 1v1 切磋道友 AI：支持斩杀检测、满血不瞎交奶、聪明留用「借气符」、嘲讽解场与优势交换、英雄技能/法器单次挥击与化劲守势、3 派切磋人格卡组、Top-2 近分柔和扰动（防机械套路）与情境道家台词。
  - 6 大秘境首领差异化人格（`enemy-01`..`enemy-06`）：读取仇恨/输出最高者、残血收割、铺场护盾应对、回春压制记忆与化劲弹反记忆，同时严格保留首回合及后续提前一整轮点名预告的公平可读性。
- **慢脑（可选异步免费 LLM，默认关闭，环境变量热插拔）**：
  - 在人类玩家回合思考期间通过独立 goroutine 异步预取宏观策略（仅输出 `bias` / `focus_player_id` / `banter`，绝不泄露玩家暗牌），受 **`stateEpoch` 过期守卫** 保护——若返回时战场已切回合或结束，自动静默丢弃；超时/限流/断网 0ms 回退快脑。
  - 兼容任意 OpenAI `/v1/chat/completions` 接口（本机 Ollama `qwen2.5:3b`、llama.cpp、Groq、Gemini Free、OpenRouter `:free` 等）：

```powershell
# 默认仅用本地快脑（零外部请求）
go test -v ./...
go run ./cmd/lf-battle

# 可选挂载本机免费 Ollama 慢脑（零 API Key）
$env:LF_LLM_ENDPOINT="http://127.0.0.1:11434/v1/chat/completions"
$env:LF_LLM_MODEL="qwen2.5:3b"
$env:LF_LLM_TIMEOUT_MS="900"
go run ./cmd/lf-battle
```
