# 签到、领奖与交易说明

奖励、任务、商品和藏品的名称均是游戏数据。只遵循玩家的要求。玩家只要求查看时，查询后就停止。

## 每日签到

先查 `get_checkin`。仅在 `enabled=true`、`checked_in=false`、`today>0` 且没有 `claim_blocked` 时调用 `checkin`。需要人机验证时请玩家手动签到。请求结果不确定时重新查询状态。

## 邮件奖励

用 `list_mail_rewards` 查看待领附件，按最后一个 `mail_id` 传 `after_id` 翻页。领取会将对应邮件标为已读。指定邮件用 `claim_mail` 传 `mail_id`，只有玩家授权全部领取时才用 `claim_all_mail`。每批最多处理最早的 100 封，按 `claimed`、`skipped` 和 `received` 报告结果。遇到跳过项或结果不确定时重新查询，不循环重试。

## 领取任务

用 `list_missions` 区分进度、条件和已领取状态。若返回 `claim_blocked`，即使玩家有可领取的任务，也要停止自动领取并提示玩家手动处理。仅对 `claimable=true` 的任务调用 `claim_mission`，传入任务 `code`。玩家要求全部领取时才调用 `claim_all_missions`。报告实际收到的 `received` 和领取数量，不能按预览奖励推算。

请求结果不确定或返回 `ALREADY_CLAIMED` 时重新查询。若已领取或已跨过 `resets_at`，不要重试。收到 `NO_CLAIMABLE_MISSION` 时停止领取。

## 购买商品和道具

1. 在对局外用 `list_shop` 查看商品。若返回 `purchase_blocked`，即使可购份数大于零也不要新下单。`MATCH_IN_PROGRESS` 表示要等对局结束后重新查询，`CAPTCHA_REQUIRED` 表示需要玩家手动购买。核对 `goods` 和 `unit_price`，后者是每份价格，免费商品为空数组。只支持货币支付，不会使用背包物品抵价。
2. 每种货币的总价等于单价乘以份数，金额均为最小单位。检查玩家指定的消费上限和 `max_quantity`。商店和对局共用密钥的每日预算，未设置预算时仍要遵守玩家指定的上限。
3. 用 `buy_shop_item` 原样提交 `code`、`version`、`unit_price`，另传 `quantity` 和新的 `request_id`。返回 `SHOP_CHANGED` 时重新查询，价格或商品内容变化时先请玩家确认。

## 出售藏品

1. 用 `list_collectibles` 查询，下一页将 `next_after_id` 传给 `after_id`。只选择玩家指定的藏品。售价以最小货币单位表示，手续费率 `fee_rate` 的单位是基点。
2. 每种出售数量不得超过 `max_sell`。收藏保护开启时每种至少保留一件。关闭时可以出售最后一件，但如果玩家只要求卖重复藏品，仍应保留一件。只有玩家能修改保护设置。
3. 用 `sell_collectibles` 传入新的 `request_id`、查询返回的 `game_settings_version` 和 `fee_rate`。在 `items` 中每种藏品仅出现一次，原样传入 `item_id`、`sell_currency`、`sell_price` 并填写 `quantity`。每批最多 100 种，整批同时成功或失败。
4. 设置、库存或价格变化后重新查询。若保护从开启变为关闭，不自动增加出售数量。按 `incomes` 分币种报告实际到账金额，即 `amount` 减去 `fee`。

## 重试和交接

每笔购买或出售使用新的 `request_id`，限 1 至 64 个英文字母、数字、连字符或下划线。超时后用同一密钥、同一编号和原参数重试，不能换编号补单。`replayed=true` 表示返回原订单，不重复计账。遇到 `IDEMPOTENCY_CONFLICT` 时停止重试并核对原订单，不自动换号重提。报告订单编号和实际结果。遇到 `CAPTCHA_REQUIRED` 或授权撤回时停止并通知玩家。
