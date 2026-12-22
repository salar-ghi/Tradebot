package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	_ "tradebot/docs"
	"tradebot/internal/config"
	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/engine"
	"tradebot/internal/handlers"
	"tradebot/internal/market"
	"tradebot/internal/meta"
	"tradebot/internal/notify"
	"tradebot/internal/risk"
	"tradebot/internal/service"
	"tradebot/internal/validation"
)

// @title Tradebot API
// @version 1.0
// @description Market history cache, deterministic Price Action analysis, walk-forward backtester, autonomous Paper Trading engine, live SSE streams, and CoinGecko asset metrics.
// @BasePath /
func main() {
	cfg := config.Load()

	store, err := db.Connect(cfg)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer store.DB.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.Migrate(ctx); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	log.Println("SQL Server connected and schema ready")

	yahooClient := market.NewYahooClient()
	binanceClient := market.NewClient()
	fundingClient := market.NewFundingClient()
	metricsClient := market.NewMetricsClient(store)
	calendarClient := market.NewCalendarClient(market.DefaultCalendarConfig())

	historySvc := service.NewHistoryService(store, binanceClient, yahooClient)
	historySvc.SetFundingClient(fundingClient)
	historySvc.SetMetricsClient(metricsClient)

	dataSvc := data.NewService(historySvc, binanceClient, fundingClient, metricsClient, calendarClient, data.DefaultConfig())
	validatorSvc := validation.NewService(dataSvc, store)
	streamHub := market.NewStreamHub(yahooClient, store, market.DefaultStreamConfig())
	paperBroker := engine.NewPaperBroker(store, 10000.0)
	botEngine := engine.NewEngine(store, historySvc, paperBroker, risk.NewManager(risk.DefaultConfig()))
	botEngine.SetDataService(dataSvc)
	botEngine.AttachStreamHub(streamHub)
	tgNotifier := notify.NewTelegramNotifier(notify.TelegramConfig{
		BotToken: cfg.TelegramBotToken,
		ChatID:   cfg.TelegramChatID,
	})
	botEngine.SetNotifier(tgNotifier)
	if tgNotifier.Enabled() {
		log.Println("Telegram notifier enabled")
	} else {
		log.Println("Telegram notifier disabled (TELEGRAM_BOT_TOKEN / TELEGRAM_CHAT_ID not set)")
	}
	lifecycleScheduler := engine.NewLifecycleScheduler(botEngine, store, store, historySvc, validatorSvc, engine.DefaultRevalidationInterval)
	lifecycleScheduler.Start()

	api := handlers.NewAPI(historySvc)
	api.SetBot(botEngine)
	api.SetStreamHub(streamHub)
	api.SetDataService(dataSvc)
	api.SetValidator(validatorSvc)
	api.SetMetaSelector(meta.NewSelector(store))
	api.SetAnalyticsStore(store)
	api.SetScheduler(lifecycleScheduler)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"http://localhost:3000", "http://127.0.0.1:3000"},
		AllowedMethods:   []string{"GET", "POST", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: false,
		MaxAge:           300,
	}))

	// Long-lived SSE endpoints and interactive Swagger UI.
	r.Get("/api/stream", api.Stream)
	r.Get("/api/bot/stream", api.BotStream)
	r.With(middleware.Timeout(10*time.Minute)).Post("/api/bot/revalidate-all", api.BotRevalidateAll)
	r.Get("/swagger", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/swagger/index.html", http.StatusMovedPermanently)
	})
	r.Get("/swagger/*", httpSwagger.WrapHandler)

	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(120 * time.Second))
		r.Get("/health", api.Health)
		r.Get("/api/timeframes", api.Timeframes)
		r.Get("/api/search", api.Search)
		r.Get("/api/symbols", api.CachedSymbols)
		r.Get("/api/history", api.History)
		r.Get("/api/metrics", api.Metrics)
		r.Get("/api/price-action", api.PriceAction)
		r.Get("/api/analyze", api.Analyze)
		r.Post("/api/validate", api.Validate)
		r.Get("/api/validation/runs", api.ValidationRuns)
		r.Get("/api/meta/decision", api.MetaDecision)
		r.Post("/api/backtest", api.RunBacktest)
		r.Get("/api/backtest/runs", api.BacktestRuns)
		r.Get("/api/bot/status", api.BotStatus)
		r.Post("/api/bot/start", api.BotStart)
		r.Post("/api/bot/stop", api.BotStop)
		r.Post("/api/bot/kill-switch", api.BotKillSwitch)
		r.Get("/api/bot/predictions", api.BotPredictions)
		r.Get("/api/bot/strategy-stats", api.BotStrategyStats)
		r.Get("/api/bot/lifecycle-events", api.BotLifecycleEvents)
		r.Get("/api/analytics/edge-breakdown", api.EdgeBreakdown)
		r.Get("/api/analytics/export-features.csv", api.ExportFeaturesCSV)
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Tradebot API listening on http://localhost:%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	lifecycleScheduler.Stop()
	_, _ = botEngine.Stop()
	streamHub.Close()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
	log.Println("server stopped")
}
