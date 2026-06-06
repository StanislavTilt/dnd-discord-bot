// Package store — простое потокобезопасное хранилище на JSON-файлах.
// Подходит для небольшого проекта; легко заменить на БД позже.
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"dndactivity/internal/dnd"
)

// Settings — глобальные настройки, редактируемые через админку.
type Settings struct {
	ActivityName   string `json:"activityName"`
	Theme          string `json:"theme"`          // "dnd2024" | "classic"
	MaxDicePerRoll int    `json:"maxDicePerRoll"` // лимит для Activity
	CritAnimations bool   `json:"critAnimations"` // включить спецэффекты крита
	WelcomeMessage string `json:"welcomeMessage"`
	BotEnabled     bool   `json:"botEnabled"`
}

// RollLog — запись истории бросков.
type RollLog struct {
	ID         string    `json:"id"`
	UserID     string    `json:"userId"`
	Username   string    `json:"username"`
	Source     string    `json:"source"` // "bot" | "activity"
	Expression string    `json:"expression"`
	Total      int       `json:"total"`
	Crit       string    `json:"crit"`
	At         time.Time `json:"at"`
}

// Character — мини-лист персонажа D&D 2024.
type Character struct {
	ID      string         `json:"id"`
	OwnerID string         `json:"ownerId"`
	Name    string         `json:"name"`
	Class   string         `json:"class"`
	Species string         `json:"species"` // "вид" в терминах D&D 2024
	Level   int            `json:"level"`
	Abils   map[string]int `json:"abilities"` // str, dex, con, int, wis, cha
	HP      int            `json:"hp"`
	MaxHP   int            `json:"maxHp"`
}

// Player — участник игры.
type Player struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Game — созданная партия с процедурным сюжетом.
type Game struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Story     dnd.Story `json:"story"`
	GuildID   string    `json:"guildId"`
	ChannelID string    `json:"channelId"`
	MessageID string    `json:"messageId"` // сообщение-приглашение в чате
	InviteURL string    `json:"inviteUrl"` // ссылка запуска Activity (если есть)
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	Status    string    `json:"status"` // "open" | "closed"
	Players   []Player  `json:"players"`
}

// Store держит всё состояние в памяти и сбрасывает на диск.
type Store struct {
	mu  sync.RWMutex
	dir string

	settings   Settings
	rolls      []RollLog
	characters map[string]*Character
	games      map[string]*Game
	sheets     map[string]*Sheet // ключ: gameID + ":" + playerID
	rules      Rules
}

// New открывает (или создаёт) хранилище в каталоге dir.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		dir:        dir,
		characters: map[string]*Character{},
		games:      map[string]*Game{},
		sheets:     map[string]*Sheet{},
		settings:   defaultSettings(),
		rules:      defaultRules(),
	}
	s.load(filepath.Join(dir, "settings.json"), &s.settings)
	s.load(filepath.Join(dir, "rolls.json"), &s.rolls)
	var chars []*Character
	s.load(filepath.Join(dir, "characters.json"), &chars)
	for _, c := range chars {
		s.characters[c.ID] = c
	}
	var games []*Game
	s.load(filepath.Join(dir, "games.json"), &games)
	for _, g := range games {
		s.games[g.ID] = g
	}
	var sheets []*Sheet
	s.load(filepath.Join(dir, "sheets.json"), &sheets)
	for _, sh := range sheets {
		s.sheets[sheetKey(sh.GameID, sh.PlayerID)] = sh
	}
	s.load(filepath.Join(dir, "rules.json"), &s.rules)
	return s, nil
}

func defaultSettings() Settings {
	return Settings{
		ActivityName:   "D&D 2024 — Стол Мастера",
		Theme:          "dnd2024",
		MaxDicePerRoll: 100,
		CritAnimations: true,
		WelcomeMessage: "Брось кубик и да пребудет с тобой натуральная 20!",
		BotEnabled:     true,
	}
}

// ── Settings ────────────────────────────────────────────────────────────

func (s *Store) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *Store) SaveSettings(v Settings) error {
	s.mu.Lock()
	s.settings = v
	s.mu.Unlock()
	return s.persist("settings.json", v)
}

// ── Rolls ───────────────────────────────────────────────────────────────

// AddRoll добавляет запись и хранит максимум 500 последних.
func (s *Store) AddRoll(r RollLog) {
	s.mu.Lock()
	s.rolls = append(s.rolls, r)
	if len(s.rolls) > 500 {
		s.rolls = s.rolls[len(s.rolls)-500:]
	}
	snapshot := make([]RollLog, len(s.rolls))
	copy(snapshot, s.rolls)
	s.mu.Unlock()
	_ = s.persist("rolls.json", snapshot)
}

// RecentRolls возвращает последние n бросков (новые сверху).
func (s *Store) RecentRolls(n int) []RollLog {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RollLog, len(s.rolls))
	copy(out, s.rolls)
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}

// Stats — агрегированная статистика для дашборда.
type Stats struct {
	TotalRolls int            `json:"totalRolls"`
	Nat20      int            `json:"nat20"`
	Nat1       int            `json:"nat1"`
	Characters int            `json:"characters"`
	Games      int            `json:"games"`
	OpenGames  int            `json:"openGames"`
	BySource   map[string]int `json:"bySource"`
}

func (s *Store) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Stats{BySource: map[string]int{}}
	st.TotalRolls = len(s.rolls)
	st.Characters = len(s.characters)
	st.Games = len(s.games)
	for _, g := range s.games {
		if g.Status == "open" {
			st.OpenGames++
		}
	}
	for _, r := range s.rolls {
		st.BySource[r.Source]++
		switch r.Crit {
		case "nat20":
			st.Nat20++
		case "nat1":
			st.Nat1++
		}
	}
	return st
}

// ── Characters ──────────────────────────────────────────────────────────

func (s *Store) Characters() []*Character {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Character, 0, len(s.characters))
	for _, c := range s.characters {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) Character(id string) (*Character, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.characters[id]
	return c, ok
}

func (s *Store) SaveCharacter(c *Character) error {
	s.mu.Lock()
	s.characters[c.ID] = c
	snapshot := make([]*Character, 0, len(s.characters))
	for _, ch := range s.characters {
		snapshot = append(snapshot, ch)
	}
	s.mu.Unlock()
	return s.persist("characters.json", snapshot)
}

func (s *Store) DeleteCharacter(id string) error {
	s.mu.Lock()
	delete(s.characters, id)
	snapshot := make([]*Character, 0, len(s.characters))
	for _, ch := range s.characters {
		snapshot = append(snapshot, ch)
	}
	s.mu.Unlock()
	return s.persist("characters.json", snapshot)
}

// ── Games ───────────────────────────────────────────────────────────────

// CreateGame сохраняет новую игру.
func (s *Store) CreateGame(g *Game) error {
	if g.Status == "" {
		g.Status = "open"
	}
	if g.CreatedAt.IsZero() {
		g.CreatedAt = time.Now()
	}
	s.mu.Lock()
	s.games[g.ID] = g
	s.mu.Unlock()
	return s.persistGames()
}

// Games возвращает все игры, новые сверху.
func (s *Store) Games() []*Game {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Game, 0, len(s.games))
	for _, g := range s.games {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// Game ищет игру по id.
func (s *Store) Game(id string) (*Game, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, ok := s.games[id]
	return g, ok
}

// CurrentGame возвращает последнюю открытую игру (для показа в Activity).
func (s *Store) CurrentGame() *Game {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var best *Game
	for _, g := range s.games {
		if g.Status != "open" {
			continue
		}
		if best == nil || g.CreatedAt.After(best.CreatedAt) {
			best = g
		}
	}
	return best
}

// AddPlayer добавляет участника в игру (без дублей). Возвращает обновлённую игру.
func (s *Store) AddPlayer(gameID string, p Player) (*Game, bool) {
	s.mu.Lock()
	g, ok := s.games[gameID]
	if !ok {
		s.mu.Unlock()
		return nil, false
	}
	exists := false
	for _, x := range g.Players {
		if x.ID == p.ID {
			exists = true
			break
		}
	}
	if !exists {
		g.Players = append(g.Players, p)
	}
	s.mu.Unlock()
	_ = s.persistGames()
	return g, true
}

// SetGameStatus меняет статус игры ("open"/"closed").
func (s *Store) SetGameStatus(id, status string) error {
	s.mu.Lock()
	if g, ok := s.games[id]; ok {
		g.Status = status
	}
	s.mu.Unlock()
	return s.persistGames()
}

// DeleteGame удаляет игру.
func (s *Store) DeleteGame(id string) error {
	s.mu.Lock()
	delete(s.games, id)
	s.mu.Unlock()
	return s.persistGames()
}

func (s *Store) persistGames() error {
	s.mu.RLock()
	snapshot := make([]*Game, 0, len(s.games))
	for _, g := range s.games {
		snapshot = append(snapshot, g)
	}
	s.mu.RUnlock()
	return s.persist("games.json", snapshot)
}

// ── persistence ─────────────────────────────────────────────────────────

func (s *Store) persist(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, name+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, name))
}

func (s *Store) load(path string, v any) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = json.Unmarshal(data, v)
}
