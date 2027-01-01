/*
 * MIT License
 *
 * Copyright (c) 2026 nuoxi4n, NuoXianTech
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

package router

import (
	"context"
	"log"

	"github.com/NuoXianTech/blindcrate/internal/apps/options/optionsapi"

	"github.com/NuoXianTech/blindcrate/docs"
	"github.com/NuoXianTech/blindcrate/internal/agentmcp"
	"github.com/NuoXianTech/blindcrate/internal/apps/admin"
	"github.com/NuoXianTech/blindcrate/internal/apps/agent/agentapi"
	"github.com/NuoXianTech/blindcrate/internal/apps/auction"
	"github.com/NuoXianTech/blindcrate/internal/apps/auction/auctionadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/audit/auditadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/auth"
	"github.com/NuoXianTech/blindcrate/internal/apps/auth/authadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/bot/botadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/checkin"
	"github.com/NuoXianTech/blindcrate/internal/apps/checkin/checkinadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/codex"
	"github.com/NuoXianTech/blindcrate/internal/apps/codex/codexadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/condition/conditionadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/effect"
	"github.com/NuoXianTech/blindcrate/internal/apps/health"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory"
	"github.com/NuoXianTech/blindcrate/internal/apps/inventory/inventoryadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/item"
	"github.com/NuoXianTech/blindcrate/internal/apps/item/itemadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/leaderboard"
	"github.com/NuoXianTech/blindcrate/internal/apps/leaderboard/leaderboardadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot"
	"github.com/NuoXianTech/blindcrate/internal/apps/loot/lootadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox"
	"github.com/NuoXianTech/blindcrate/internal/apps/mailbox/mailboxadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/match"
	"github.com/NuoXianTech/blindcrate/internal/apps/match/matchadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/mission"
	"github.com/NuoXianTech/blindcrate/internal/apps/mission/missionadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/pack"
	"github.com/NuoXianTech/blindcrate/internal/apps/playersettings"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked"
	"github.com/NuoXianTech/blindcrate/internal/apps/ranked/rankedadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/redeem"
	"github.com/NuoXianTech/blindcrate/internal/apps/redeem/redeemadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/season"
	"github.com/NuoXianTech/blindcrate/internal/apps/season/seasonadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings"
	"github.com/NuoXianTech/blindcrate/internal/apps/settings/settingsadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/shop"
	"github.com/NuoXianTech/blindcrate/internal/apps/shop/shopadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/stats"
	"github.com/NuoXianTech/blindcrate/internal/apps/upload"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue"
	"github.com/NuoXianTech/blindcrate/internal/apps/venue/venueadmin"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet"
	"github.com/NuoXianTech/blindcrate/internal/apps/wallet/walletadmin"
	"github.com/NuoXianTech/blindcrate/internal/cache"
	"github.com/NuoXianTech/blindcrate/internal/captcha"
	"github.com/NuoXianTech/blindcrate/internal/config"
	"github.com/NuoXianTech/blindcrate/internal/db"
	"github.com/NuoXianTech/blindcrate/internal/logger"
	"github.com/NuoXianTech/blindcrate/internal/ratelimit"
	"github.com/NuoXianTech/blindcrate/internal/storage"
	"github.com/NuoXianTech/blindcrate/internal/tracing"
	"github.com/NuoXianTech/blindcrate/internal/version"
	"github.com/NuoXianTech/blindcrate/internal/ws"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

func Serve() {
	defer logger.Sync()
	defer tracing.Shutdown(context.Background())

	// 运行模式
	if config.Config.App.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	// 初始化路由
	r := gin.New()
	r.Use(gin.Recovery())

	// 只采信可信代理转发的 X-Forwarded-For, 否则客户端可以伪造 IP 绕过按 IP 的限流
	if err := r.SetTrustedProxies(config.Config.App.TrustedProxies); err != nil {
		log.Fatalf("[API] set trusted proxies failed: %v\n", err)
	}

	// 本地存储的上传文件, 访问前缀为站内路径时由 API 提供访问, 不需要会话
	if _, err := storage.Default(); err != nil {
		log.Fatalf("[API] init storage failed: %v\n", err)
	}
	if dir, prefix, ok := storage.Local(); ok {
		r.GET(prefix+"/*key", storage.LocalHandler(dir))
		r.HEAD(prefix+"/*key", storage.LocalHandler(dir))
	}

	// Session, 复用全局 db.Redis 连接池并挂在 otelgin 之后以便纳入链路追踪
	sessionStore, err := newRedisSessionStore(
		db.Redis,
		auth.SessionKeyPrefix,
		[]byte(config.Config.App.SessionSecret),
	)
	if err != nil {
		log.Fatalf("[API] init session store failed: %v\n", err)
	}
	sessionStore.Options(
		sessions.Options{
			Path:     "/",
			Domain:   config.Config.App.SessionDomain,
			MaxAge:   config.Config.App.SessionAge,
			HttpOnly: config.Config.App.SessionHttpOnly,
			Secure:   config.Config.App.SessionSecure, // 若用 HTTPS 可以设 true
		},
	)

	// 中间件: otelgin 需在 session 之前, 确保会话读写携带请求 Trace Context
	r.Use(
		otelgin.Middleware(config.Config.App.AppName),
		loggerMiddleware(),
		sessions.Sessions(config.Config.App.SessionCookieName, sessionStore),
	)

	apiGroup := r.Group(config.Config.App.APIPrefix, noStoreMiddleware())
	{
		if config.Config.App.Env == "development" {
			// Swagger
			docs.SwaggerInfo.Version = version.Version
			apiGroup.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
		}

		// API V1, 按是否需要登录、是否需要管理员分为三段
		apiV1Router := apiGroup.Group("/v1")
		apiV1Router.POST("/mcp", ratelimit.ByIP("mcp", ratelimit.PerMinute(300)), agentmcp.Handler())
		publicRoutes(apiV1Router)
		userRoutes(apiV1Router.Group("", auth.LoginRequired()))
		adminRoutes(apiV1Router.Group("/admin", auth.LoginRequired(), admin.LoginAdminRequired()))
	}

	// 启动跨实例配置缓存失效订阅
	cache.Start()

	// WebSocket 推送
	if err := ws.Start(); err != nil {
		log.Fatalf("[API] start websocket failed: %v\n", err)
	}

	// Serve
	if err := r.Run(config.Config.App.Addr); err != nil {
		log.Fatalf("[API] serve api failed: %v\n", err)
	}
}

// publicRoutes 不需要登录的接口
func publicRoutes(r *gin.RouterGroup) {
	// Health
	r.GET("/health", health.Health)
	r.GET("/ready", health.Ready)

	// Auth
	r.POST("/auth/login", ratelimit.ByIP("auth:login", ratelimit.PerMinute(10)), captcha.Required(captcha.SceneLogin), auth.Login)
	r.POST("/auth/register", ratelimit.ByIP("auth:register", ratelimit.PerHour(10)), captcha.Required(captcha.SceneRegister), auth.Register)
	r.POST("/auth/register/code", ratelimit.ByIP("auth:send_register_code", ratelimit.PerHour(10)), captcha.Required(captcha.SceneRegister), auth.SendRegisterCode)
	r.POST("/auth/logout", auth.Logout)

	// Settings
	r.GET("/settings/public", settings.PublicSettings)

	// Item
	r.GET("/qualities", item.ListQualities)
}

// userRoutes 需要登录的接口, 登录校验已在外层加上
func userRoutes(r *gin.RouterGroup) {
	r.POST("/options/:source/query", optionsapi.Player)
	r.GET("/settings/captcha/:scene", captcha.GetStatus)
	r.GET("/player-settings", playersettings.GetSettings)
	r.GET("/agent-tokens", agentapi.List)
	r.GET("/agent-tokens/skill", agentapi.DownloadSkill)
	r.POST("/agent-tokens", ratelimit.ByUser("agent:create", ratelimit.PerHour(20)), agentapi.Create)
	r.PATCH("/agent-tokens/:id", ratelimit.ByUser("agent:update", ratelimit.PerMinute(30)), agentapi.Update)
	r.DELETE("/agent-tokens/:id", agentapi.Revoke)
	r.PATCH("/player-settings", ratelimit.ByUser("player_settings:update", ratelimit.PerMinute(60)), playersettings.UpdateSettings)
	// Auth
	r.GET("/auth/user-info", auth.UserInfo)
	r.PATCH("/auth/user-info", auth.UpdateUserInfo)
	r.PUT("/auth/password", ratelimit.ByUser("auth:change_password", ratelimit.PerHour(10)), auth.ChangePassword)
	r.POST("/auth/email/code", ratelimit.ByUser("auth:send_email_code", ratelimit.PerHour(10)), auth.SendEmailCode)
	r.POST("/auth/email/verify", auth.VerifyEmail)

	// WebSocket
	r.GET("/ws", ws.Connect)

	// Wallet
	walletRouter := r.Group("/wallet")
	{
		walletRouter.GET("/balances", wallet.ListBalances)
		walletRouter.GET("/transactions", wallet.ListTransactions)
		walletRouter.GET("/biz-types", wallet.ListBizTypes)
	}

	// Inventory
	inventoryRouter := r.Group("/inventory")
	{
		inventoryRouter.GET("/items", inventory.ListItems)
		inventoryRouter.GET("/transactions", inventory.ListTransactions)
		inventoryRouter.GET("/biz-types", inventory.ListBizTypes)
		inventoryRouter.POST("/sell", inventory.SellItems)
		inventoryRouter.GET("/sell-orders", inventory.ListSellOrders)
		inventoryRouter.GET("/items/:item_id/use", effect.GetItemUse)
		inventoryRouter.POST("/items/:item_id/use", ratelimit.ByUser("item:use", ratelimit.PerMinute(60)), effect.UseItem)
	}

	// Loot
	r.GET("/loot-pools/:code/odds", loot.GetPoolOdds)

	// Venue
	venueRouter := r.Group("/venues")
	{
		venueRouter.GET("", venue.ListVenues)
		venueRouter.GET("/:code", venue.GetVenue)
	}

	// Match
	matchmakingRouter := r.Group("/matchmaking")
	{
		matchmakingRouter.GET("", match.GetMatchmaking)
		matchmakingRouter.POST("", ratelimit.ByUser("match:join", ratelimit.PerMinute(30)), match.JoinMatchmaking)
		matchmakingRouter.DELETE("", match.LeaveMatchmaking)
	}
	matchRouter := r.Group("/matches")
	{
		matchRouter.GET("", match.ListMatches)
		matchRouter.GET("/current", match.GetCurrentMatch)
		matchRouter.GET("/:id", match.GetMatch)
	}

	// Auction
	auctionRouter := r.Group("/auctions")
	{
		auctionRouter.GET("/carry", auction.ListCarry)
		auctionRouter.PUT("/carry", auction.PutCarry)
		auctionRouter.GET("/:match_id", auction.GetAuction)
		auctionRouter.GET("/:match_id/items", auction.ListUsableItems)
	}

	// Leaderboard
	leaderboardRouter := r.Group("/leaderboards")
	{
		leaderboardRouter.GET("", leaderboard.ListBoards)
		leaderboardRouter.GET("/:code", ratelimit.ByUser("leaderboard:get", ratelimit.PerMinute(60)), leaderboard.GetBoard)
	}

	// Stats
	r.GET("/stats", stats.GetStats)

	// Season
	r.GET("/seasons/current", season.GetCurrent)

	// Ranked
	rankedRouter := r.Group("/ranked")
	{
		rankedRouter.GET("/rating", ranked.GetRating)
		rankedRouter.GET("/tiers", ranked.ListTiers)
	}

	// Shop
	shopRouter := r.Group("/shop")
	{
		shopRouter.GET("/items", shop.ListItems)
		shopRouter.GET("/orders", shop.ListOrders)
		shopRouter.POST("/orders", ratelimit.ByUser("shop:buy", ratelimit.PerMinute(60)), captcha.Required(captcha.SceneShop), shop.CreateOrder)
	}

	// Mailbox
	mailRouter := r.Group("/mails")
	{
		mailRouter.GET("", mailbox.ListMails)
		mailRouter.GET("/counts", mailbox.GetCounts)
		mailRouter.POST("/read-all", mailbox.ReadAllMails)
		mailRouter.POST("/claim-all", ratelimit.ByUser("mail:claim", ratelimit.PerMinute(60)), mailbox.ClaimAllMails)
		mailRouter.POST("/:id/read", mailbox.ReadMail)
		mailRouter.POST("/:id/claim", ratelimit.ByUser("mail:claim", ratelimit.PerMinute(60)), mailbox.ClaimMail)
		mailRouter.DELETE("/:id", mailbox.DeleteMail)
	}

	// Mission
	missionRouter := r.Group("/missions")
	{
		missionRouter.GET("", mission.ListMissions)
		missionRouter.POST("/claim-all", ratelimit.ByUser("mission:claim_all", ratelimit.PerMinute(30)), captcha.Required(captcha.SceneMission), mission.ClaimAllMissions)
		missionRouter.POST("/:code/claim", ratelimit.ByUser("mission:claim", ratelimit.PerMinute(60)), captcha.Required(captcha.SceneMission), mission.ClaimMission)
	}

	// Checkin
	checkinRouter := r.Group("/checkin")
	{
		checkinRouter.GET("", checkin.GetCheckin)
		checkinRouter.POST("", ratelimit.ByUser("checkin", ratelimit.PerMinute(30)), captcha.Required(captcha.SceneCheckin), checkin.DoCheckin)
	}

	// Codex
	codexRouter := r.Group("/codex")
	{
		codexRouter.GET("", codex.GetCodex)
		codexRouter.POST("/sets/claim-all", ratelimit.ByUser("codex:claim_all", ratelimit.PerMinute(30)), codex.ClaimAllCodexSets)
		codexRouter.POST("/sets/:code/claim", ratelimit.ByUser("codex:claim", ratelimit.PerMinute(60)), codex.ClaimCodexSet)
	}

	// Redeem
	r.POST("/redeem", ratelimit.ByUser("redeem", ratelimit.PerMinute(10)), redeem.RedeemCode)

	// Upload
	r.POST("/uploads", ratelimit.ByUser("upload", ratelimit.PerHour(60)), upload.CreateUpload)
}

// adminRoutes 管理后台的接口, 登录和管理员校验已在外层加上
func adminRoutes(r *gin.RouterGroup) {
	r.POST("/options/:source/query", optionsapi.Admin)
	// User
	userAdminRouter := r.Group("/users")
	{
		userAdminRouter.GET("", authadmin.ListUsers)
		userAdminRouter.PATCH("/:id", authadmin.UpdateUser)
		userAdminRouter.PUT("/:id/ban", authadmin.BanUser)
		userAdminRouter.DELETE("/:id/ban", authadmin.UnbanUser)
		userAdminRouter.PUT("/:id/disabled", authadmin.SetUserDisabled)
		userAdminRouter.PUT("/:id/password", authadmin.SetUserPassword)
		userAdminRouter.GET("/:id/wallet/balances", walletadmin.ListUserBalances)
		userAdminRouter.POST("/:id/wallet/adjust", walletadmin.AdjustUserBalance)
		userAdminRouter.GET("/:id/inventory/items", inventoryadmin.ListUserInventory)
		userAdminRouter.POST("/:id/inventory/adjust", inventoryadmin.AdjustUserInventory)
	}

	// Currency
	currencyAdminRouter := r.Group("/currencies")
	{
		currencyAdminRouter.GET("", walletadmin.ListCurrencies)
		currencyAdminRouter.POST("", walletadmin.CreateCurrency)
		currencyAdminRouter.PUT("/:code", walletadmin.UpdateCurrency)
	}

	// Wallet
	walletAdminRouter := r.Group("/wallet")
	{
		walletAdminRouter.GET("/transactions", walletadmin.ListWalletTransactions)
	}

	// Item
	itemAdminRouter := r.Group("/items")
	{
		itemAdminRouter.GET("", itemadmin.ListItems)
		itemAdminRouter.GET("/categories", itemadmin.ListItemCategories)
		itemAdminRouter.GET("/effects", itemadmin.ListItemEffects)
		itemAdminRouter.POST("", itemadmin.CreateItem)
		itemAdminRouter.PUT("/:id", itemadmin.UpdateItem)
		itemAdminRouter.DELETE("/:id", itemadmin.DeleteItem)
	}

	// Quality
	qualityAdminRouter := r.Group("/qualities")
	{
		qualityAdminRouter.GET("", itemadmin.ListQualities)
		qualityAdminRouter.POST("", itemadmin.CreateQuality)
		qualityAdminRouter.PUT("/:level", itemadmin.UpdateQuality)
		qualityAdminRouter.DELETE("/:level", itemadmin.DeleteQuality)
	}

	// Loot
	lootPoolAdminRouter := r.Group("/loot-pools")
	{
		lootPoolAdminRouter.GET("", lootadmin.ListLootPools)
		lootPoolAdminRouter.POST("", lootadmin.CreateLootPool)
		lootPoolAdminRouter.PUT("/:id", lootadmin.UpdateLootPool)
		lootPoolAdminRouter.DELETE("/:id", lootadmin.DeleteLootPool)
		lootPoolAdminRouter.GET("/:id/entries", lootadmin.ListLootPoolEntries)
		lootPoolAdminRouter.PUT("/:id/entries", lootadmin.ReplaceLootPoolEntries)
	}

	// Venue
	venueAdminRouter := r.Group("/venues")
	{
		venueAdminRouter.GET("", venueadmin.ListVenues)
		venueAdminRouter.POST("", venueadmin.CreateVenue)
		venueAdminRouter.POST("/simulate", ratelimit.ByUser("admin:venue_simulate", ratelimit.PerMinute(30)), venueadmin.SimulateVenue)
		venueAdminRouter.POST("/recalibrate", ratelimit.ByUser("admin:venue_recalibrate", ratelimit.PerMinute(2)), venueadmin.RecalibrateVenues)
		venueAdminRouter.PUT("/:id", venueadmin.UpdateVenue)
		venueAdminRouter.DELETE("/:id", venueadmin.DeleteVenue)
	}

	// Bot
	botAdminRouter := r.Group("/bot")
	{
		botAdminRouter.GET("/names", botadmin.ListBotNames)
		botAdminRouter.POST("/names", botadmin.CreateBotNames)
		botAdminRouter.PUT("/names/:id", botadmin.UpdateBotName)
		botAdminRouter.DELETE("/names/:id", botadmin.DeleteBotName)
		botAdminRouter.GET("/personas", botadmin.ListBotPersonas)
		botAdminRouter.POST("/personas", botadmin.CreateBotPersona)
		botAdminRouter.PUT("/personas/:id", botadmin.UpdateBotPersona)
		botAdminRouter.DELETE("/personas/:id", botadmin.DeleteBotPersona)
		botAdminRouter.GET("/strategies", botadmin.ListBotStrategies)
	}

	// Condition
	conditionAdminRouter := r.Group("/conditions")
	{
		conditionAdminRouter.GET("/types", conditionadmin.ListConditionTypes)
		conditionAdminRouter.POST("/simulate", conditionadmin.Simulate)
	}

	// Match
	matchAdminRouter := r.Group("/matches")
	{
		matchAdminRouter.GET("", matchadmin.ListMatches)
		matchAdminRouter.POST("/:id/cancel", matchadmin.CancelMatch)
	}

	// Auction
	auctionAdminRouter := r.Group("/auctions")
	{
		auctionAdminRouter.GET("/:match_id", auctionadmin.GetAuction)
	}

	// Leaderboard
	leaderboardAdminRouter := r.Group("/leaderboards")
	{
		leaderboardAdminRouter.GET("", leaderboardadmin.ListLeaderboards)
		leaderboardAdminRouter.GET("/metrics", leaderboardadmin.ListLeaderboardMetrics)
		leaderboardAdminRouter.POST("", leaderboardadmin.CreateLeaderboard)
		leaderboardAdminRouter.PUT("/:id", leaderboardadmin.UpdateLeaderboard)
		leaderboardAdminRouter.DELETE("/:id", leaderboardadmin.DeleteLeaderboard)
	}

	// Season
	seasonAdminRouter := r.Group("/seasons")
	{
		seasonAdminRouter.GET("", seasonadmin.ListSeasons)
		seasonAdminRouter.POST("", seasonadmin.CreateSeason)
		seasonAdminRouter.PUT("/:id", seasonadmin.UpdateSeason)
		seasonAdminRouter.DELETE("/:id", seasonadmin.DeleteSeason)
		seasonAdminRouter.POST("/:id/end", seasonadmin.EndSeason)
	}

	// Ranked
	rankedTierAdminRouter := r.Group("/ranked/tiers")
	{
		rankedTierAdminRouter.GET("", rankedadmin.ListRankedTiers)
		rankedTierAdminRouter.POST("", rankedadmin.CreateRankedTier)
		rankedTierAdminRouter.PUT("/:id", rankedadmin.UpdateRankedTier)
		rankedTierAdminRouter.DELETE("/:id", rankedadmin.DeleteRankedTier)
	}
	rankedSuspectAdminRouter := r.Group("/ranked/suspects")
	{
		rankedSuspectAdminRouter.GET("", rankedadmin.ListRankedSuspects)
		rankedSuspectAdminRouter.POST("/review", rankedadmin.ReviewRankedSuspect)
	}

	// Shop
	shopAdminRouter := r.Group("/shop")
	{
		shopAdminRouter.GET("/items", shopadmin.ListShopItems)
		shopAdminRouter.POST("/items", shopadmin.CreateShopItem)
		shopAdminRouter.PUT("/items/:id", shopadmin.UpdateShopItem)
		shopAdminRouter.DELETE("/items/:id", shopadmin.DeleteShopItem)
		shopAdminRouter.GET("/orders", shopadmin.ListShopOrders)
		shopAdminRouter.POST("/orders/:id/refund", shopadmin.RefundShopOrder)
	}

	// Mailbox
	mailAdminRouter := r.Group("/mails")
	{
		mailAdminRouter.GET("", mailboxadmin.ListMails)
		mailAdminRouter.GET("/sources", mailboxadmin.ListMailSources)
		mailAdminRouter.POST("", mailboxadmin.SendMails)
	}
	mailBroadcastAdminRouter := r.Group("/mail-broadcasts")
	{
		mailBroadcastAdminRouter.POST("", mailboxadmin.CreateMailBroadcast)
		mailBroadcastAdminRouter.POST("/:id/revoke", mailboxadmin.RevokeMailBroadcast)
	}

	// Mission
	missionAdminRouter := r.Group("/missions")
	{
		missionAdminRouter.GET("", missionadmin.ListMissions)
		missionAdminRouter.GET("/options", missionadmin.ListMissionOptions)
		missionAdminRouter.POST("", missionadmin.CreateMission)
		missionAdminRouter.PUT("/:id", missionadmin.UpdateMission)
		missionAdminRouter.DELETE("/:id", missionadmin.DeleteMission)
	}

	// Checkin
	checkinAdminRouter := r.Group("/checkin")
	{
		checkinAdminRouter.GET("/days", checkinadmin.ListCheckinDays)
		checkinAdminRouter.PUT("/days", checkinadmin.UpdateCheckinDays)
	}

	// Codex
	codexAdminRouter := r.Group("/codex/sets")
	{
		codexAdminRouter.GET("", codexadmin.ListCodexSets)
		codexAdminRouter.POST("", codexadmin.CreateCodexSet)
		codexAdminRouter.PUT("/:id", codexadmin.UpdateCodexSet)
		codexAdminRouter.DELETE("/:id", codexadmin.DeleteCodexSet)
	}

	// Redeem
	redeemAdminRouter := r.Group("/redeem")
	{
		redeemAdminRouter.GET("/batches", redeemadmin.ListRedeemBatches)
		redeemAdminRouter.POST("/batches", redeemadmin.CreateRedeemBatch)
		redeemAdminRouter.PUT("/batches/:id", redeemadmin.UpdateRedeemBatch)
		redeemAdminRouter.DELETE("/batches/:id", redeemadmin.DeleteRedeemBatch)
		redeemAdminRouter.GET("/batches/:id/codes", redeemadmin.ListRedeemBatchCodes)
		redeemAdminRouter.GET("/records", redeemadmin.ListRedeemRecords)
	}

	// Inventory
	inventoryAdminRouter := r.Group("/inventory")
	{
		inventoryAdminRouter.GET("/transactions", inventoryadmin.ListInventoryTransactions)
	}

	// Settings
	settingsAdminRouter := r.Group("/settings")
	{
		settingsAdminRouter.GET("", settingsadmin.ListSettings)
		settingsAdminRouter.GET("/:key", settingsadmin.GetSetting)
		settingsAdminRouter.PUT("/:key", settingsadmin.UpdateSetting)
		settingsAdminRouter.POST("/:key/reset", settingsadmin.ResetSetting)
		settingsAdminRouter.POST("/mail/test", ratelimit.ByUser("admin:mail_test", ratelimit.PerMinute(5)), settingsadmin.TestMail)
	}

	// Pack
	packAdminRouter := r.Group("/packs")
	{
		packAdminRouter.GET("/sections", pack.ListPackSections)
		packAdminRouter.POST("/export", ratelimit.ByUser("admin:pack_export", ratelimit.PerMinute(10)), pack.ExportPack)
		packAdminRouter.POST("/preview", ratelimit.ByUser("admin:pack_import", ratelimit.PerMinute(20)), pack.PreviewPack)
		packAdminRouter.POST("/import", ratelimit.ByUser("admin:pack_import", ratelimit.PerMinute(20)), pack.ImportPack)
		packAdminRouter.GET("/imports", pack.ListPackImports)
		packAdminRouter.GET("/imports/:id", pack.GetPackImport)
	}

	// Version
	r.GET("/version", health.Version)

	// Audit Log
	r.GET("/audit-logs", auditadmin.ListAuditLogs)
	r.GET("/audit-logs/actions", auditadmin.ListAuditActions)
}
