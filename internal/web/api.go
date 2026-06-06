package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"dndactivity/internal/dice"
	"dndactivity/internal/dnd"
	"dndactivity/internal/store"
)

// ── Public: roll ────────────────────────────────────────────────────────

type rollRequest struct {
	Expr     string `json:"expr"`
	Username string `json:"username"`
	UserID   string `json:"userId"`
}

func (s *Server) handleRoll(w http.ResponseWriter, r *http.Request) {
	var req rollRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	res, err := dice.Roll(req.Expr)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// Лимит кубиков из настроек.
	max := s.store.Settings().MaxDicePerRoll
	count := 0
	for _, g := range res.Groups {
		count += len(g.Dice)
	}
	if max > 0 && count > max {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("слишком много кубиков (макс %d)", max),
		})
		return
	}

	username := strings.TrimSpace(req.Username)
	if username == "" {
		username = "Гость"
	}
	s.store.AddRoll(store.RollLog{
		ID:         fmt.Sprintf("%s-%d", req.UserID, time.Now().UnixNano()),
		UserID:     req.UserID,
		Username:   username,
		Source:     "activity",
		Expression: res.Expression,
		Total:      res.Total,
		Crit:       res.Crit,
		At:         time.Now(),
	})
	writeJSON(w, http.StatusOK, res)
}

// ── Public: content (пресеты, классы, настройки для UI) ──────────────────

func (s *Server) handleContent(w http.ResponseWriter, r *http.Request) {
	st := s.store.Settings()
	writeJSON(w, http.StatusOK, map[string]any{
		"clientId":       s.cfg.ClientID,
		"activityName":   st.ActivityName,
		"theme":          st.Theme,
		"welcomeMessage": st.WelcomeMessage,
		"critAnimations": st.CritAnimations,
		"presets":        dnd.Presets,
		"classes":        dnd.Classes2024,
		"species":        dnd.Species2024,
	})
}

// handleFeed — лента последних бросков для живого обновления в Activity.
func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.RecentRolls(15))
}

// handleCurrentGame отдаёт текущую игру. Сюжет раскрывается только после того,
// как игрок (playerId) заполнил лист персонажа.
func (s *Server) handleCurrentGame(w http.ResponseWriter, r *http.Request) {
	g := s.store.CurrentGame()
	if g == nil {
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	playerID := r.URL.Query().Get("playerId")
	_, hasSheet := s.store.Sheet(g.ID, playerID)

	resp := map[string]any{
		"active":   true,
		"id":       g.ID,
		"title":    g.Title,
		"players":  g.Players,
		"hasSheet": hasSheet,
	}
	if hasSheet {
		// Лист заполнен — раскрываем сюжет.
		resp["story"] = g.Story
		resp["narrative"] = g.Story.Narrative()
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleGetRules — правила создания персонажа для формы листа в Activity.
func (s *Server) handleGetRules(w http.ResponseWriter, r *http.Request) {
	rules := s.store.Rules()
	writeJSON(w, http.StatusOK, map[string]any{
		"rules":     rules,
		"abilities": dnd.Abilities,
		"classes":   dnd.Classes2024,
		"species":   dnd.Species2024,
	})
}

// handleGetSheet возвращает лист персонажа игрока в игре (или 404, если нет).
func (s *Server) handleGetSheet(w http.ResponseWriter, r *http.Request) {
	gameID := r.URL.Query().Get("gameId")
	playerID := r.URL.Query().Get("playerId")
	sh, ok := s.store.Sheet(gameID, playerID)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"exists": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"exists": true, "sheet": sh})
}

// handleSaveSheet принимает заполненный игроком лист персонажа.
func (s *Server) handleSaveSheet(w http.ResponseWriter, r *http.Request) {
	var sh store.Sheet
	if err := json.NewDecoder(r.Body).Decode(&sh); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	if sh.PlayerID == "" {
		sh.PlayerID = "guest"
	}
	game, ok := s.store.Game(sh.GameID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "игра не найдена"})
		return
	}
	if strings.TrimSpace(sh.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "укажите имя персонажа"})
		return
	}
	if sh.Age < 1 || sh.Age > 9999 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "укажите корректный возраст"})
		return
	}

	rules := s.store.Rules()
	// Характеристики должны быть перестановкой стандартного набора (правила игры).
	if !isPermutation(abilityValues(sh.Abilities), rules.StandardArray) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "характеристики должны точно соответствовать стандартному набору",
		})
		return
	}
	// Число перков не должно превышать лимит вида.
	limit := rules.PerksBySpecies[sh.Species]
	if len(sh.Perks) > limit {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("для вида «%s» доступно перков: %d", sh.Species, limit),
		})
		return
	}

	if err := s.store.SaveSheet(&sh); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Игрок присоединяется к игре, как только заполнил лист.
	s.store.AddPlayer(game.ID, store.Player{ID: sh.PlayerID, Name: sh.Name})

	// Возвращаем разблокированный сюжет.
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"story":     game.Story,
		"narrative": game.Story.Narrative(),
	})
}

// handleGameSheets — листы персонажей игры (для админки).
func (s *Server) handleGameSheets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.SheetsForGame(r.PathValue("id")))
}

// handleListChannels возвращает текстовые каналы Discord для публикации игры.
func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	if s.pub == nil {
		writeJSON(w, http.StatusOK, map[string]any{"botОnline": false, "channels": []any{}})
		return
	}
	chans, err := s.pub.TextChannels()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"botOnline": false, "channels": []any{}, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"botOnline": true, "channels": chans})
}

// handlePublishGame публикует игру ботом в выбранный текстовый канал.
func (s *Server) handlePublishGame(w http.ResponseWriter, r *http.Request) {
	if s.pub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "бот не подключён"})
		return
	}
	var req struct {
		ChannelID string `json:"channelId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ChannelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "не указан канал"})
		return
	}
	g, ok := s.store.Game(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "игра не найдена"})
		return
	}
	msgID, err := s.pub.PublishGame(req.ChannelID, g)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "не удалось отправить: " + err.Error()})
		return
	}
	// Запоминаем, куда опубликовали (для обновления списка игроков по кнопке).
	g.ChannelID = req.ChannelID
	g.MessageID = msgID
	_ = s.store.CreateGame(g)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messageId": msgID})
}

func (s *Server) handleGetRulesAdmin(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Rules())
}

func (s *Server) handlePutRules(w http.ResponseWriter, r *http.Request) {
	var rules store.Rules
	if err := json.NewDecoder(r.Body).Decode(&rules); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	if err := s.store.SaveRules(rules); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.store.Rules())
}

// handleLogs отдаёт последние записи лога для админки.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if s.logs == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, s.logs.Entries(300))
}

// handleDiagnostics — быстрый статус настройки (видно в админке).
func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	d := map[string]any{
		"publicURL":       s.cfg.PublicURL,
		"httpsPublic":     strings.HasPrefix(s.cfg.PublicURL, "https://"),
		"clientIdSet":     s.cfg.ClientID != "",
		"oauthConfigured": s.cfg.OAuthEnabled(),
		"llmEnabled":      s.cfg.LLMEnabled(),
		"botConnected":    s.pub != nil,
	}
	if s.pub != nil {
		if chans, err := s.pub.TextChannels(); err == nil {
			d["channelCount"] = len(chans)
		} else {
			d["channelsError"] = err.Error()
		}
		if cmds, err := s.pub.AppCommands(); err == nil {
			d["commands"] = cmds
			hasEntry := false
			for _, c := range cmds {
				if t, _ := c["type"].(float64); t == 4 {
					hasEntry = true
				}
			}
			d["hasEntryPoint"] = hasEntry
		} else {
			d["commandsError"] = err.Error()
		}
		if app, err := s.pub.AppInfo(); err == nil {
			// EMBEDDED = 1<<17 (Activities включены в портале).
			flags, _ := app["flags"].(float64)
			d["activitiesEnabled"] = (int64(flags) & (1 << 17)) != 0
			d["appName"] = app["name"]
		} else {
			d["appError"] = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, d)
}

// abilityValues собирает значения характеристик в срез.
func abilityValues(m map[string]int) []int {
	out := make([]int, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// isPermutation проверяет, что a и b — одинаковые мультимножества.
func isPermutation(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	count := map[int]int{}
	for _, v := range a {
		count[v]++
	}
	for _, v := range b {
		count[v]--
		if count[v] < 0 {
			return false
		}
	}
	return true
}

// ── Admin: games ────────────────────────────────────────────────────────

func (s *Server) handleListGames(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Games())
}

// handleCreateGame создаёт игру из админки (генерирует сюжет; без привязки к чату).
func (s *Server) handleCreateGame(w http.ResponseWriter, r *http.Request) {
	theme := r.URL.Query().Get("theme")
	story := s.llm.StoryOrFallback(r.Context(), theme)
	g := &store.Game{
		ID:        fmt.Sprintf("game-%d", time.Now().UnixNano()),
		Title:     story.Title,
		Story:     story,
		CreatedBy: "admin",
		CreatedAt: time.Now(),
		Status:    "open",
	}
	if err := s.store.CreateGame(g); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) handleCloseGame(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetGameStatus(r.PathValue("id"), "closed"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteGame(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteGame(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ── Public: OAuth2 token exchange для Embedded App SDK ───────────────────

type tokenRequest struct {
	Code string `json:"code"`
}

func (s *Server) handleDiscordToken(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.OAuthEnabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "OAuth не настроен (нет CLIENT_ID/SECRET)",
		})
		return
	}
	var req tokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "нет кода авторизации"})
		return
	}

	form := url.Values{
		"client_id":     {s.cfg.ClientID},
		"client_secret": {s.cfg.ClientSecret},
		"grant_type":    {"authorization_code"},
		"code":          {req.Code},
	}
	resp, err := http.PostForm("https://discord.com/api/oauth2/token", form)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Discord недоступен"})
		return
	}
	defer resp.Body.Close()

	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if body.AccessToken == "" {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "не удалось получить токен"})
		return
	}
	// Фронтенду отдаём только access_token.
	writeJSON(w, http.StatusOK, map[string]string{"access_token": body.AccessToken})
}

// ── Admin: auth ─────────────────────────────────────────────────────────

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	if !s.checkCredentials(req.User, req.Pass) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "неверный логин или пароль"})
		return
	}
	s.issueSession(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSession(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": s.validSession(r)})
}

// ── Admin: stats / settings / rolls ─────────────────────────────────────

func (s *Server) handleAdminStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Stats())
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Settings())
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var st store.Settings
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	if st.MaxDicePerRoll < 1 || st.MaxDicePerRoll > 200 {
		st.MaxDicePerRoll = 100
	}
	if err := s.store.SaveSettings(st); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminRolls(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.RecentRolls(100))
}

// ── Admin: characters CRUD ──────────────────────────────────────────────

func (s *Server) handleListCharacters(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Characters())
}

func (s *Server) handleSaveCharacter(w http.ResponseWriter, r *http.Request) {
	var c store.Character
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "плохой JSON"})
		return
	}
	if strings.TrimSpace(c.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "имя обязательно"})
		return
	}
	if c.ID == "" {
		c.ID = fmt.Sprintf("char-%d", time.Now().UnixNano())
	}
	if c.Level < 1 {
		c.Level = 1
	}
	if err := s.store.SaveCharacter(&c); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteCharacter(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteCharacter(id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
