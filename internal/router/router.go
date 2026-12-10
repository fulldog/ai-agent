package router

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/webapp/go-app/ai-agent/internal/app"
	"github.com/webapp/go-app/ai-agent/internal/handler"
	"github.com/webapp/go-app/ai-agent/internal/middleware"
)

// Setup 注册全局中间件与 HTTP 路由，返回可 ListenAndServe 的 Gin Engine。
func Setup(application *app.App) *gin.Engine {
	cfg := application.Config
	if cfg.Server.Mode == "release" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	// 全局中间件：CORS → panic 恢复 → 请求日志落库/zap → Prometheus HTTP 指标
	r.Use(middleware.CORS(cfg))
	r.Use(middleware.Recover(application.Log))
	accessLog := application.AccessLog
	if accessLog == nil {
		accessLog = application.Log
	}
	r.Use(middleware.RequestLog(cfg, application.DB, accessLog))
	if cfg.Metrics.Enabled {
		r.Use(middleware.Metrics())
	}

	// ---------- 公开路由（无需 X-API-Key）----------
	healthH := &handler.HealthHandler{DB: application.DB, DBEnabled: cfg.Database.IsEnabled()}
	r.GET("/health", healthH.Health) // 健康检查，含 DB 连通性
	// 生成文件下载。编号不可猜测，故不走 API Key，方便钉钉里直接打开。
	exportH := &handler.ExportHandler{Files: application.Exports}
	r.GET("/api/v1/exports/:id", exportH.Download)

	// Prometheus 抓取端点；protect=true 时需 admin API Key
	if cfg.Metrics.Enabled {
		metricsHandler := promhttp.Handler()
		if cfg.Metrics.Protect {
			r.GET(cfg.Metrics.Path, middleware.AdminAPIKey(cfg), gin.WrapH(metricsHandler))
		} else {
			r.GET(cfg.Metrics.Path, gin.WrapH(metricsHandler))
		}
	}

	// ---------- 业务 Handler ----------
	convH := &handler.ConversationHandler{Chat: application.Chat}
	chatH := &handler.ChatHandler{Chat: application.Chat, FileExtract: application.FileExtract, DB: application.DB}
	intentH := &handler.IntentHandler{Intent: application.Intent}
	agentH := &handler.AgentHandler{Agent: application.Agent}
	corpusH := &handler.CorpusHandler{Corpus: application.Corpus, FileExtract: application.FileExtract}
	dingH := &handler.DingTalkHandler{Bot: application.DingTalk}
	ragH := &handler.RAGHandler{RAG: application.RAG}
	logsH := &handler.LogsHandler{DB: application.DB}
	modelsH := &handler.ModelsHandler{Pool: application.LLMPool}

	needDB := middleware.RequireDB(application.DB)

	// ---------- /api/v1（鉴权已跳过，无需 X-API-Key）----------
	v1 := r.Group("/api/v1")
	v1.Use(middleware.APIKey(cfg))
	v1.Use(middleware.UserID())
	{
		v1.GET("/models", modelsH.List) // 已配置的 LLM 厂商列表（不含密钥）
		v1.GET("/models/available", modelsH.Available)

		// 无库可用：文件分析、意图分析
		v1.POST("/chat/analyze", chatH.Analyze)
		v1.POST("/chat/analyze/stream", chatH.AnalyzeStream)
		v1.POST("/chat/intent", intentH.AnalyzeIntent)

		// 以下依赖 PostgreSQL
		dbGroup := v1.Group("")
		dbGroup.Use(needDB)
		{
			dbGroup.POST("/conversations", convH.Create)
			dbGroup.GET("/conversations", convH.List)
			dbGroup.GET("/conversations/:id", convH.Get)
			dbGroup.DELETE("/conversations/:id", convH.Delete)
			dbGroup.GET("/conversations/:id/messages", convH.Messages)

			dbGroup.POST("/chat/completions", chatH.Completions)
			dbGroup.POST("/chat/completions/stream", chatH.CompletionsStream)

			dbGroup.GET("/agent/tools", agentH.ListTools)
			dbGroup.POST("/agent/runs", agentH.Run)
			dbGroup.POST("/agent/runs/stream", agentH.RunStream)
			dbGroup.GET("/agent/runs", agentH.List)
			dbGroup.GET("/agent/runs/:id", agentH.Get)

			dbGroup.POST("/corpora", corpusH.Create)
			dbGroup.GET("/corpora", corpusH.List)
			dbGroup.GET("/corpora/:id", corpusH.Get)
			dbGroup.PATCH("/corpora/:id", corpusH.Update)
			dbGroup.DELETE("/corpora/:id", corpusH.Delete)
			dbGroup.POST("/corpora/:id/documents", corpusH.AddDocument)
			dbGroup.GET("/corpora/:id/documents", corpusH.ListDocuments)
			dbGroup.GET("/corpora/:id/documents/:doc_id", corpusH.GetDocument)
			dbGroup.GET("/corpora/:id/documents/:doc_id/file", corpusH.DownloadDocument)
			dbGroup.POST("/corpora/:id/documents/:doc_id/reupload", corpusH.ReuploadDocument)
			dbGroup.DELETE("/corpora/:id/documents/:doc_id", corpusH.DeleteDocument)
			dbGroup.POST("/corpora/:id/reindex", corpusH.Reindex)

			dbGroup.GET("/dingtalk/reply-mode", dingH.GetReplyMode)
			dbGroup.PUT("/dingtalk/reply-mode", dingH.SetReplyMode)
			dbGroup.GET("/dingtalk/chats", dingH.ListChats)
			dbGroup.POST("/dingtalk/messages", dingH.SendGroupMessage)
			dbGroup.POST("/dingtalk/chats/:id/messages", dingH.SendGroupMessage)
			dbGroup.PUT("/dingtalk/chats/:id/dictionary", dingH.SetChatDictionary)
			dbGroup.PUT("/dingtalk/chats/:id/corpora", dingH.SetChatCorpora)
			dbGroup.PUT("/dingtalk/chats/:id/prefix", dingH.SetChatPrefix)
			dbGroup.PUT("/dingtalk/chats/:id/history-limit", dingH.SetChatHistoryLimit)
			dbGroup.PUT("/dingtalk/chats/:id/tools", dingH.SetChatTools)
			dbGroup.PUT("/dingtalk/chats/:id/reply-mode", dingH.SetChatReplyMode)
			dbGroup.PUT("/dingtalk/chats/:id/llm", dingH.SetChatLLM)
			dbGroup.PUT("/dingtalk/chats/:id/recharge", dingH.SetChatRecharge)

			dbGroup.POST("/rag/search", ragH.Search)

			dbGroup.GET("/logs/requests", logsH.ListRequests)
			dbGroup.GET("/logs/requests/:id", logsH.GetRequest)
			dbGroup.GET("/stats/tokens", logsH.TokenUsage)
		}
	}

	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{
			"error":      gin.H{"code": "not_found", "message": "route not found"},
			"request_id": c.Writer.Header().Get("X-Request-ID"),
		})
	})
	return r
}
