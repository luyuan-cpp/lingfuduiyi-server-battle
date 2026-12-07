# 灵符对弈 (`lingfuduiyi-server-battle`) 独立多人实时卡牌战斗服

零第三方 Go 依赖的独立权威战斗服，支持 **1–5 人弹性开战**（单人秒开秘境 / 1–5 人联机共斗 6 大秘境首领 / 1v1 实时 PvP 对弈 / 2–5 人论道擂台桌），内置 RFC 6455 WebSocket（WSS/WS）+ CORS、HMAC-SHA256 签名建房与 3 次退避重试结算回调、断线安全重连与空闲房间回收。

```powershell
go test -v ./...
go run ./cmd/lf-battle
```
