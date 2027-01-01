# 恢复与停止

- 请求超时或断线先查 `get_match(request_id)`。编号丢失用 `get_current_match`，只找回本密钥的排队或对局。账号忙但返回 `idle` 时不要另开一局。
- 开局重试必须沿用原编号、地图、模式和练习条件。`forming` 稍后重查，`not_found` 短暂等待后再查一次，仍找不到就停。`expired`、`cancelled`、`rejected` 均停止并报告原因。
- 遇到 `ROUND_CLOSED` 或 `BID_ALREADY_SUBMITTED` 先刷新状态。核对 `round`、`self.submitted` 和 `actions`，不要把旧价格带入新轮次。道具超时按轮次和物品编号核对 `self.uses`，不确定是否生效时停止消耗。
- 限流按 `retry_after_ms` 或 HTTP `Retry-After` 退避。权限失效、入口关闭或无法继续行动时，及时通知玩家接手。
- 排队约 3 分钟未开局会退出。玩家要求停止时，排队中调用 `cancel_matchmaking` 并确认返回状态。已开局不能取消，停止代操作并提醒玩家在网页接手。
