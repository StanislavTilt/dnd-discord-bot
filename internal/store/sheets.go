package store

import (
	"time"

	"dndactivity/internal/dnd"
)

// Rules — настраиваемые админом правила создания персонажа.
type Rules struct {
	// Сколько перков получает персонаж каждого вида (species → количество).
	PerksBySpecies map[string]int `json:"perksBySpecies"`
	// Доступные для выбора перки, оружие, броня, снаряжение, языки.
	Perks     []string `json:"perks"`
	Weapons   []string `json:"weapons"`
	Armor     []string `json:"armor"`
	Items     []string `json:"items"`
	Languages []string `json:"languages"`
	// Стандартный набор значений характеристик (правила игры).
	StandardArray []int `json:"standardArray"`
}

// Sheet — заполненный игроком лист персонажа в рамках конкретной игры.
type Sheet struct {
	GameID    string         `json:"gameId"`
	PlayerID  string         `json:"playerId"`
	Name      string         `json:"name"`
	Age       int            `json:"age"`
	Species   string         `json:"species"`
	Class     string         `json:"class"`
	Abilities map[string]int `json:"abilities"`
	Perks     []string       `json:"perks"`
	Weapons   []string       `json:"weapons"`
	Armor     []string       `json:"armor"`
	Items     []string       `json:"items"`
	Languages []string       `json:"languages"`
	Backstory string         `json:"backstory"`
	CreatedAt time.Time      `json:"createdAt"`
}

func defaultRules() Rules {
	perks := map[string]int{}
	for _, sp := range dnd.Species2024 {
		perks[sp] = 1 // по умолчанию 1 перк; «Человек» получает 2 (правила 2024)
	}
	perks["Человек"] = 2
	return Rules{
		PerksBySpecies: perks,
		Perks:          append([]string(nil), dnd.Feats2024...),
		Weapons:        append([]string(nil), dnd.DefaultWeapons...),
		Armor:          append([]string(nil), dnd.DefaultArmor...),
		Items:          append([]string(nil), dnd.DefaultItems...),
		Languages:      append([]string(nil), dnd.Languages2024...),
		StandardArray:  append([]int(nil), dnd.StandardArray...),
	}
}

func sheetKey(gameID, playerID string) string { return gameID + ":" + playerID }

// ── Rules ────────────────────────────────────────────────────────────────

func (s *Store) Rules() Rules {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rules
}

// PerksForSpecies возвращает разрешённое число перков для вида.
func (s *Store) PerksForSpecies(species string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rules.PerksBySpecies[species]
}

func (s *Store) SaveRules(r Rules) error {
	if len(r.StandardArray) == 0 {
		r.StandardArray = append([]int(nil), dnd.StandardArray...)
	}
	if r.PerksBySpecies == nil {
		r.PerksBySpecies = map[string]int{}
	}
	s.mu.Lock()
	s.rules = r
	s.mu.Unlock()
	return s.persist("rules.json", r)
}

// ── Sheets ───────────────────────────────────────────────────────────────

// Sheet возвращает лист персонажа игрока в игре (если заполнен).
func (s *Store) Sheet(gameID, playerID string) (*Sheet, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sh, ok := s.sheets[sheetKey(gameID, playerID)]
	return sh, ok
}

// SheetsForGame возвращает все листы персонажей конкретной игры.
func (s *Store) SheetsForGame(gameID string) []*Sheet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Sheet
	for _, sh := range s.sheets {
		if sh.GameID == gameID {
			out = append(out, sh)
		}
	}
	return out
}

// SaveSheet сохраняет лист персонажа.
func (s *Store) SaveSheet(sh *Sheet) error {
	if sh.CreatedAt.IsZero() {
		sh.CreatedAt = time.Now()
	}
	s.mu.Lock()
	s.sheets[sheetKey(sh.GameID, sh.PlayerID)] = sh
	snapshot := make([]*Sheet, 0, len(s.sheets))
	for _, x := range s.sheets {
		snapshot = append(snapshot, x)
	}
	s.mu.Unlock()
	return s.persist("sheets.json", snapshot)
}
