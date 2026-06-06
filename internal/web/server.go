// Package web поднимает HTTP-сервер: фронтенд Discord Activity, REST API
// и админ-панель.
package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"

	"dndactivity/internal/config"
	"dndactivity/internal/llm"
	"dndactivity/internal/logbuf"
	"dndactivity/internal/store"
)

//go:embed all:static
var staticFS embed.FS

// Channel — текстовый канал Discord для публикации игры.
type Channel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Guild string `json:"guild"`
}

// Publisher публикует игру в канал Discord (реализуется ботом). Может быть nil,
// если бот выключен.
type Publisher interface {
	TextChannels() ([]Channel, error)
	PublishGame(channelID string, g *store.Game) (messageID string, err error)
	AppCommands() ([]map[string]any, error)
	AppInfo() (map[string]any, error)
}

// Server держит зависимости HTTP-слоя.
type Server struct {
	cfg   *config.Config
	store *store.Store
	llm   *llm.Client
	pub   Publisher
	logs  *logbuf.Buffer
	mux   *http.ServeMux
}

// New собирает роутер. pub может быть nil (бот выключен).
func New(cfg *config.Config, st *store.Store, l *llm.Client, pub Publisher, logs *logbuf.Buffer) *Server {
	s := &Server{cfg: cfg, store: st, llm: l, pub: pub, logs: logs, mux: http.NewServeMux()}
	s.routes()
	return s
}

// Handler отдаёт http.Handler для запуска.
func (s *Server) Handler() http.Handler { return logRequests(s.mux) }

func (s *Server) routes() {
	// ── Публичный API (Activity) ──
	s.mux.HandleFunc("POST /api/roll", s.handleRoll)
	s.mux.HandleFunc("GET /api/content", s.handleContent)
	s.mux.HandleFunc("GET /api/feed", s.handleFeed)
	s.mux.HandleFunc("GET /api/game/current", s.handleCurrentGame)
	s.mux.HandleFunc("GET /api/rules", s.handleGetRules)
	s.mux.HandleFunc("GET /api/sheet", s.handleGetSheet)
	s.mux.HandleFunc("POST /api/sheet", s.handleSaveSheet)
	s.mux.HandleFunc("POST /api/discord/token", s.handleDiscordToken)

	// ── Админ API ──
	// Вход в админку не требуется — панель открыта целиком (локальный инструмент).
	s.mux.HandleFunc("POST /api/admin/login", s.handleAdminLogin)
	s.mux.HandleFunc("POST /api/admin/logout", s.handleAdminLogout)
	s.mux.HandleFunc("GET /api/admin/me", s.handleAdminMe)
	s.mux.HandleFunc("GET /api/admin/stats", s.handleAdminStats)
	s.mux.HandleFunc("GET /api/admin/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/admin/settings", s.handlePutSettings)
	s.mux.HandleFunc("GET /api/admin/rolls", s.handleAdminRolls)
	s.mux.HandleFunc("GET /api/admin/characters", s.handleListCharacters)
	s.mux.HandleFunc("POST /api/admin/characters", s.handleSaveCharacter)
	s.mux.HandleFunc("DELETE /api/admin/characters/{id}", s.handleDeleteCharacter)
	s.mux.HandleFunc("GET /api/admin/games", s.handleListGames)
	s.mux.HandleFunc("POST /api/admin/games", s.handleCreateGame)
	s.mux.HandleFunc("POST /api/admin/games/{id}/close", s.handleCloseGame)
	s.mux.HandleFunc("DELETE /api/admin/games/{id}", s.handleDeleteGame)
	s.mux.HandleFunc("GET /api/admin/games/{id}/sheets", s.handleGameSheets)
	s.mux.HandleFunc("GET /api/admin/channels", s.handleListChannels)
	s.mux.HandleFunc("POST /api/admin/games/{id}/publish", s.handlePublishGame)
	s.mux.HandleFunc("GET /api/admin/rules", s.handleGetRulesAdmin)
	s.mux.HandleFunc("PUT /api/admin/rules", s.handlePutRules)
	s.mux.HandleFunc("GET /api/admin/logs", s.handleLogs)
	s.mux.HandleFunc("GET /api/admin/diagnostics", s.handleDiagnostics)

	// ── Статика ──
	activity, _ := fs.Sub(staticFS, "static/activity")
	admin, _ := fs.Sub(staticFS, "static/admin")
	s.mux.Handle("/admin/", http.StripPrefix("/admin/", noCache(http.FileServer(http.FS(admin)))))
	s.mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/", http.StatusFound)
	})
	s.mux.Handle("/", noCache(http.FileServer(http.FS(activity))))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// noCache запрещает кэширование статики, чтобы браузер всегда брал свежие
// HTML/CSS/JS (у встроенных файлов нет mod-time, иначе кэш «залипает»).
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		next.ServeHTTP(w, r)
	})
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		log.Printf("http: %s %s", r.Method, r.URL.Path)
	})
}
