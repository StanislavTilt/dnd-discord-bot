// Command server запускает HTTP-сервер (Activity + API + админка) и,
// если задан токен, Discord-бота.
package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"dndactivity/internal/bot"
	"dndactivity/internal/config"
	"dndactivity/internal/llm"
	"dndactivity/internal/logbuf"
	"dndactivity/internal/store"
	"dndactivity/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)

	// Кольцевой буфер логов — виден в админке; дублируем в stderr.
	logs := logbuf.New(800)
	log.SetOutput(io.MultiWriter(os.Stderr, logs))

	cfg := config.Load()

	st, err := store.New(cfg.DataDir)
	if err != nil {
		log.Fatalf("store: %v", err)
	}

	// LLM-клиент для генерации сюжетов (фолбэк на процедурный, если нет ключа).
	llmClient := llm.New(cfg.AnthropicKey, cfg.AnthropicModel)
	if cfg.LLMEnabled() {
		log.Printf("llm: генерация сюжетов через Claude (%s)", cfg.AnthropicModel)
	} else {
		log.Printf("llm: ANTHROPIC_API_KEY не задан — сюжеты генерируются процедурно")
	}

	// Discord-бот создаём ДО веб-сервера, чтобы передать его как «публикатора»
	// (веб-админка через бота постит игры в чат). Подключение — ниже, в Start().
	var b *bot.Bot
	if cfg.BotEnabled() {
		b, err = bot.New(cfg.BotToken, cfg.GuildID, cfg.PublicURL, cfg.ClientID, st, llmClient)
		if err != nil {
			log.Printf("bot: не удалось создать: %v", err)
			b = nil
		}
	} else {
		log.Printf("bot: DISCORD_BOT_TOKEN не задан — бот выключен (веб работает)")
	}

	var pub web.Publisher
	if b != nil {
		pub = botPublisher{b}
	}

	// HTTP-сервер.
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           web.New(cfg, st, llmClient, pub, logs).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Printf("web: слушаю %s (Activity: %s , админка: %s/admin )", cfg.HTTPAddr, cfg.PublicURL, cfg.PublicURL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("web: %v", err)
		}
	}()

	// Подключаем бота и регистрируем команды.
	if b != nil {
		if err := b.Start(); err != nil {
			log.Printf("bot: не удалось запустить: %v", err)
			b = nil
		}
	}

	// Ожидание сигнала завершения.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Printf("завершение...")

	if b != nil {
		b.Stop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// botPublisher адаптирует бота к интерфейсу web.Publisher.
type botPublisher struct{ b *bot.Bot }

func (p botPublisher) TextChannels() ([]web.Channel, error) {
	chans, err := p.b.TextChannels()
	if err != nil {
		return nil, err
	}
	out := make([]web.Channel, len(chans))
	for i, c := range chans {
		out[i] = web.Channel{ID: c.ID, Name: c.Name, Guild: c.Guild}
	}
	return out, nil
}

func (p botPublisher) PublishGame(channelID string, g *store.Game) (string, error) {
	return p.b.PublishGame(channelID, g)
}

func (p botPublisher) AppCommands() ([]map[string]any, error) {
	return p.b.AppCommands()
}

func (p botPublisher) AppInfo() (map[string]any, error) {
	return p.b.AppInfo()
}
