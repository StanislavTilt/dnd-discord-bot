// Package llm генерирует сюжеты походов через Claude API (Anthropic).
// Если ключ не задан или запрос упал — откатывается на процедурный генератор dnd.
package llm

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"strings"
	"time"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"dndactivity/internal/dnd"
)

// systemPrompt стабилен между запросами — кэшируется (prompt caching).
const systemPrompt = `Ты — гейм-мастер D&D 2024 (2024 Player's Handbook). Генерируй завязки походов
на русском языке: атмосферные, в духе тёмного фэнтези, пригодные для одной партии.

Отвечай ИСКЛЮЧИТЕЛЬНО валидным JSON-объектом без markdown, без пояснений, без текста до или после.
Схема (все поля — строки на русском):
{
  "title":    "название похода, 2-4 слова",
  "tone":     "жанр/тон одной фразой",
  "hook":     "завязка, 1-2 предложения — что втягивает героев",
  "location": "место действия",
  "quest":    "цель отряда, начни с глагола в инфинитиве",
  "villain":  "антагонист с именем/титулом",
  "twist":    "неожиданный поворот сюжета",
  "reward":   "награда за успех",
  "seed":     "короткий запоминающийся девиз похода"
}`

// Client оборачивает Anthropic SDK.
type Client struct {
	api     anthropic.Client
	model   anthropic.Model
	enabled bool
}

// New создаёт клиент. Пустой apiKey => enabled=false (используется фолбэк).
func New(apiKey, model string) *Client {
	if apiKey == "" {
		return &Client{enabled: false}
	}
	if model == "" {
		model = string(anthropic.ModelClaudeOpus4_8)
	}
	return &Client{
		api:     anthropic.NewClient(option.WithAPIKey(apiKey)),
		model:   anthropic.Model(model),
		enabled: true,
	}
}

// Enabled сообщает, доступна ли LLM-генерация.
func (c *Client) Enabled() bool { return c.enabled }

// GenerateStory вызывает Claude и возвращает структурированный сюжет.
// theme — необязательная подсказка («подземелье», «интрига при дворе» и т.п.).
func (c *Client) GenerateStory(ctx context.Context, theme string) (dnd.Story, error) {
	if !c.enabled {
		return dnd.Story{}, fmt.Errorf("llm выключен")
	}

	// Уникальный сид в пользовательском сообщении — чтобы каждый поход отличался,
	// при этом system-prompt остаётся неизменным и кэшируется.
	ask := "Сгенерируй новый уникальный поход."
	if t := strings.TrimSpace(theme); t != "" {
		ask += " Тематика: " + t + "."
	}
	ask += fmt.Sprintf(" (seed:%s)", nonce())

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	resp, err := c.api.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     c.model,
		MaxTokens: 1024,
		System: []anthropic.TextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		// Сюжет — короткая креативная задача; отключаем размышления ради скорости.
		Thinking: anthropic.ThinkingConfigParamUnion{OfDisabled: &anthropic.ThinkingConfigDisabledParam{}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(ask)),
		},
	})
	if err != nil {
		return dnd.Story{}, fmt.Errorf("claude: %w", err)
	}

	var text strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	story, err := parseStory(text.String())
	if err != nil {
		return dnd.Story{}, err
	}
	if r := resp.Usage.CacheReadInputTokens; r > 0 {
		log.Printf("llm: сюжет сгенерирован (cache_read=%d токенов)", r)
	}
	return story, nil
}

// parseStory извлекает JSON-объект из ответа (на случай обрамляющего текста).
func parseStory(s string) (dnd.Story, error) {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return dnd.Story{}, fmt.Errorf("в ответе нет JSON")
	}
	var st dnd.Story
	if err := json.Unmarshal([]byte(s[start:end+1]), &st); err != nil {
		return dnd.Story{}, fmt.Errorf("разбор JSON: %w", err)
	}
	if strings.TrimSpace(st.Title) == "" {
		return dnd.Story{}, fmt.Errorf("пустой сюжет")
	}
	return st, nil
}

// StoryOrFallback пытается LLM, при неудаче — процедурный генератор.
func (c *Client) StoryOrFallback(ctx context.Context, theme string) dnd.Story {
	if c.enabled {
		if st, err := c.GenerateStory(ctx, theme); err == nil {
			return st
		} else {
			log.Printf("llm: фолбэк на процедурный генератор: %v", err)
		}
	}
	return dnd.GenerateStory()
}

func nonce() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		b[i] = alphabet[n.Int64()]
	}
	return string(b)
}
