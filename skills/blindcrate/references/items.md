# 对局道具

玩家明确授权、`get_player.use_items` 和 `actions.can_use_item` 均为真时才考虑消耗。用 `list_items(request_id)` 核对库存和效果，检查 `self.uses_left` 与 `self.uses`。同一轮不能重复使用同一道具，整局共用次数。

先判断情报能否改变出价。估值跨越成交上限时可查价值区间，轮廓稀少时可补扫，关键判断依赖主持人时可验证提示。预览下一拍品只影响资金预留。效果以实际地图和道具为准，别按名称猜测。

时间充足且情报值得消耗时，调用 `use_item(request_id, round, item_id)`。读最新情报后重新估价。时间紧先出价，超时按[恢复流程](recovery.md)核对，禁止盲目重试。
