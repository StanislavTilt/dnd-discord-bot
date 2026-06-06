// Package bot реализует Discord-бота на discordgo со слэш-командами D&D
// и кнопкой запуска Activity.
package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"dndactivity/internal/dice"
	"dndactivity/internal/dnd"
	"dndactivity/internal/llm"
	"dndactivity/internal/store"
)

// Bot оборачивает сессию discordgo.
type Bot struct {
	session   *discordgo.Session
	store     *store.Store
	guildID   string
	publicURL string
	clientID  string // нужен для создания Activity-invite (target_application_id)
	llm       *llm.Client
	cmdIDs    []*discordgo.ApplicationCommand
}

// New создаёт бота, но не подключается.
func New(token, guildID, publicURL, clientID string, st *store.Store, l *llm.Client) (*Bot, error) {
	s, err := discordgo.New("Bot " + token)
	if err != nil {
		return nil, err
	}
	// Guilds — каналы/гильдии; GuildVoiceStates — узнать, в каком голосовом
	// канале сидит игрок (чтобы запустить Activity именно там).
	s.Identify.Intents = discordgo.IntentsGuilds | discordgo.IntentsGuildVoiceStates
	b := &Bot{session: s, store: st, guildID: guildID, publicURL: publicURL, clientID: clientID, llm: l}
	s.AddHandler(b.onInteraction)
	s.AddHandler(func(_ *discordgo.Session, r *discordgo.Ready) {
		log.Printf("bot: вошёл как %s#%s", r.User.Username, r.User.Discriminator)
	})
	return b, nil
}

// Start подключается и регистрирует команды.
func (b *Bot) Start() error {
	if err := b.session.Open(); err != nil {
		return err
	}
	if err := b.registerCommands(); err != nil {
		return err
	}
	b.registerEntryPoint()
	return nil
}

// registerEntryPoint регистрирует «команду входа» (PRIMARY_ENTRY_POINT) с
// handler=DISCORD_LAUNCH_ACTIVITY. Без неё Discord не может запустить Activity
// («Не удалось начать активность… нет основной команды входа»). discordgo не
// поддерживает этот тип, поэтому шлём сырой REST-запрос.
func (b *Bot) registerEntryPoint() {
	if b.session.State == nil || b.session.State.User == nil {
		return
	}
	appID := b.session.State.User.ID
	body := map[string]any{
		"name":              "launch",
		"description":       "Открыть стол D&D 2024 (Activity)",
		"type":              4,           // PRIMARY_ENTRY_POINT
		"handler":           2,           // DISCORD_LAUNCH_ACTIVITY — Discord сам запускает Activity
		"integration_types": []int{0, 1}, // GUILD_INSTALL + USER_INSTALL
		"contexts":          []int{0, 1, 2},
	}
	// Entry-point команда ОБЯЗАНА быть глобальной (гильдейская запрещена Discord,
	// code 50222). Глобальные команды распространяются по клиентам до ~1 часа.
	if _, err := b.session.Request("POST", discordgo.EndpointApplicationGlobalCommands(appID), body); err != nil {
		log.Printf("bot: не удалось зарегистрировать команду входа в Activity: %v", err)
		return
	}
	log.Printf("bot: глобальная команда входа в Activity зарегистрирована (клиенту видна в течение ~часа)")
}

// Stop снимает команды (если в гильдии) и закрывает соединение.
func (b *Bot) Stop() {
	for _, c := range b.cmdIDs {
		_ = b.session.ApplicationCommandDelete(b.session.State.User.ID, b.guildID, c.ID)
	}
	_ = b.session.Close()
}

var commands = []*discordgo.ApplicationCommand{
	{
		Name:        "roll",
		Description: "Бросить кубики по выражению, напр. 2d20+5 или 4d6kh3",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionString,
				Name:        "expr",
				Description: "Выражение броска (2d6+3, 1d20, 4d6kh3)",
				Required:    true,
			},
		},
	},
	{
		Name:        "d20",
		Description: "Проверка d20 с модификатором и преимуществом/помехой",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionInteger,
				Name:        "mod",
				Description: "Модификатор (например 5 или -1)",
				Required:    false,
			},
			{
				Type:        discordgo.ApplicationCommandOptionString,
				Name:        "mode",
				Description: "Режим броска",
				Required:    false,
				Choices: []*discordgo.ApplicationCommandOptionChoice{
					{Name: "Обычный", Value: "normal"},
					{Name: "Преимущество", Value: "adv"},
					{Name: "Помеха", Value: "dis"},
				},
			},
		},
	},
	{
		Name:        "dnd",
		Description: "Справка по классам D&D 2024 и запуск Activity",
	},
	{
		Name:        "newgame",
		Description: "Создать новую игру: бот сгенерирует сюжет и пришлёт приглашение в Activity",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:         discordgo.ApplicationCommandOptionChannel,
				Name:         "voice",
				Description:  "Голосовой канал для запуска Activity (необязательно)",
				Required:     false,
				ChannelTypes: []discordgo.ChannelType{discordgo.ChannelTypeGuildVoice},
			},
		},
	},
}

func (b *Bot) registerCommands() error {
	for _, c := range commands {
		created, err := b.session.ApplicationCommandCreate(b.session.State.User.ID, b.guildID, c)
		if err != nil {
			return fmt.Errorf("регистрация команды %s: %w", c.Name, err)
		}
		b.cmdIDs = append(b.cmdIDs, created)
	}
	scope := "глобально"
	if b.guildID != "" {
		scope = "в гильдии " + b.guildID
	}
	log.Printf("bot: зарегистрировано %d команд(ы) %s", len(b.cmdIDs), scope)
	return nil
}

func (b *Bot) onInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	switch i.Type {
	case discordgo.InteractionApplicationCommand:
		switch i.ApplicationCommandData().Name {
		case "roll":
			b.handleRoll(s, i)
		case "d20":
			b.handleD20(s, i)
		case "dnd":
			b.handleDnD(s, i)
		case "newgame":
			b.handleNewGame(s, i)
		}
	case discordgo.InteractionMessageComponent:
		id := i.MessageComponentData().CustomID
		if strings.HasPrefix(id, "join_game:") {
			b.handleJoinGame(s, i, strings.TrimPrefix(id, "join_game:"))
		}
	}
}

func (b *Bot) handleRoll(s *discordgo.Session, i *discordgo.InteractionCreate) {
	expr := optString(i, "expr", "1d20")
	res, err := dice.Roll(expr)
	if err != nil {
		respondError(s, i, err.Error())
		return
	}
	b.logRoll(i, "bot", res)
	respond(s, i, b.rollEmbed(res))
}

func (b *Bot) handleD20(s *discordgo.Session, i *discordgo.InteractionCreate) {
	mod := int(optInt(i, "mod", 0))
	mode := optString(i, "mode", "normal")
	res, err := dice.RollD20(mod, mode)
	if err != nil {
		respondError(s, i, err.Error())
		return
	}
	b.logRoll(i, "bot", res)
	respond(s, i, b.rollEmbed(res))
}

func (b *Bot) handleDnD(s *discordgo.Session, i *discordgo.InteractionCreate) {
	embed := &discordgo.MessageEmbed{
		Title:       "🐉 D&D 2024 — Классы",
		Description: "12 классов из Player's Handbook 2024. Жми кнопку, чтобы открыть Activity с анимированными кубиками.",
		Color:       0xb02e26,
	}
	for _, c := range dnd.Classes2024 {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:   c.Icon + " " + c.Name,
			Value:  fmt.Sprintf("Кость хитов: %s\n%s", c.HitDie, c.Primary),
			Inline: true,
		})
	}
	components := []discordgo.MessageComponent{
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{
				Label: "Открыть Activity",
				Style: discordgo.LinkButton,
				URL:   b.publicURL,
				Emoji: &discordgo.ComponentEmoji{Name: "🎲"},
			},
		}},
	}
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Embeds:     []*discordgo.MessageEmbed{embed},
			Components: components,
		},
	})
}

// handleNewGame генерирует сюжет, создаёт игру и постит приглашение с кнопками.
func (b *Bot) handleNewGame(s *discordgo.Session, i *discordgo.InteractionCreate) {
	user := interactionUser(i)

	// Откладываем ответ: генерация сюжета через LLM может занять несколько секунд.
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
	})

	story := b.llm.StoryOrFallback(context.Background(), "")

	game := &store.Game{
		ID:        fmt.Sprintf("game-%d", time.Now().UnixNano()),
		Title:     story.Title,
		Story:     story,
		GuildID:   i.GuildID,
		ChannelID: i.ChannelID,
		CreatedAt: time.Now(),
		Status:    "open",
	}
	if user != nil {
		game.CreatedBy = user.ID
		game.Players = []store.Player{{ID: user.ID, Name: displayName(user)}}
	}

	// Пытаемся создать Activity-invite на голосовой канал (если указан).
	if vc := optChannel(i, "voice"); vc != "" && b.clientID != "" {
		if url, err := b.createActivityInvite(vc); err != nil {
			log.Printf("bot: не удалось создать Activity-invite: %v", err)
		} else {
			game.InviteURL = url
		}
	}

	if err := b.store.CreateGame(game); err != nil {
		editDeferredText(s, i, "⚠️ не удалось сохранить игру")
		return
	}

	// Редактируем отложенный ответ финальной карточкой игры.
	embeds := []*discordgo.MessageEmbed{b.gameEmbed(game)}
	comps := b.gameComponents(game)
	msg, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Embeds:     &embeds,
		Components: &comps,
	})
	if err != nil {
		log.Printf("bot: ответ newgame: %v", err)
		return
	}
	// Запоминаем ID сообщения, чтобы обновлять список игроков по кнопке.
	game.MessageID = msg.ID
	_ = b.store.CreateGame(game)
}

func editDeferredText(s *discordgo.Session, i *discordgo.InteractionCreate, text string) {
	_, _ = s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{Content: &text})
}

// handleJoinGame: добавляет игрока, шлёт ему ЛИЧНОЕ (эфемерное) сообщение с
// кнопками запуска Activity и обновляет публичный список игроков.
func (b *Bot) handleJoinGame(s *discordgo.Session, i *discordgo.InteractionCreate, gameID string) {
	user := interactionUser(i)
	if user == nil {
		return
	}
	game, ok := b.store.AddPlayer(gameID, store.Player{ID: user.ID, Name: displayName(user)})
	if !ok {
		_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{Content: "⚠️ Игра не найдена", Flags: discordgo.MessageFlagsEphemeral},
		})
		return
	}

	// Личное сообщение с кнопками входа.
	comps, hasActivity := b.personalJoinComponents(s, i, user)
	content := fmt.Sprintf("✅ Ты присоединился к походу «%s»!\n", game.Title)
	if hasActivity {
		content += "Жми **«Запустить Activity»**, чтобы открыть стол прямо в Discord, или открой в браузере."
	} else {
		content += "Зайди в **голосовой канал** и нажми «Присоединиться» снова, чтобы запустить Activity в Discord. Либо открой стол в браузере:"
	}
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content:    content,
			Components: comps,
			Flags:      discordgo.MessageFlagsEphemeral,
		},
	})

	// Обновляем публичное сообщение-приглашение новым списком игроков.
	b.refreshGameMessage(s, game)
}

// personalJoinComponents строит кнопки личного сообщения:
//   - «Запустить Activity» — discord.gg-ссылка на голосовой канал игрока (если он
//     в голосовом канале и задан CLIENT_ID);
//   - «Открыть в браузере» — PUBLIC_URL.
func (b *Bot) personalJoinComponents(s *discordgo.Session, i *discordgo.InteractionCreate, user *discordgo.User) ([]discordgo.MessageComponent, bool) {
	row := discordgo.ActionsRow{}
	hasActivity := false

	if b.clientID != "" && i.GuildID != "" && s.State != nil {
		if vs, err := s.State.VoiceState(i.GuildID, user.ID); err == nil && vs != nil && vs.ChannelID != "" {
			if url, err := b.createActivityInvite(vs.ChannelID); err != nil {
				log.Printf("bot: invite для запуска Activity не создан: %v", err)
			} else {
				row.Components = append(row.Components, discordgo.Button{
					Label: "Запустить Activity",
					Style: discordgo.LinkButton,
					URL:   url,
					Emoji: &discordgo.ComponentEmoji{Name: "🚀"},
				})
				hasActivity = true
			}
		}
	}

	if b.publicURL != "" {
		row.Components = append(row.Components, discordgo.Button{
			Label: "Открыть в браузере",
			Style: discordgo.LinkButton,
			URL:   b.publicURL,
			Emoji: &discordgo.ComponentEmoji{Name: "🌐"},
		})
	}

	if len(row.Components) == 0 {
		return nil, false
	}
	return []discordgo.MessageComponent{row}, hasActivity
}

// refreshGameMessage перерисовывает публичное сообщение игры (список игроков).
func (b *Bot) refreshGameMessage(s *discordgo.Session, g *store.Game) {
	if g.ChannelID == "" || g.MessageID == "" {
		return
	}
	embeds := []*discordgo.MessageEmbed{b.gameEmbed(g)}
	comps := b.gameComponents(g)
	_, err := s.ChannelMessageEditComplex(&discordgo.MessageEdit{
		Channel:    g.ChannelID,
		ID:         g.MessageID,
		Embeds:     &embeds,
		Components: &comps,
	})
	if err != nil {
		log.Printf("bot: не удалось обновить сообщение игры: %v", err)
	}
}

// createActivityInvite создаёт приглашение запуска Embedded App в голосовом канале.
// discordgo.ChannelInviteCreate не передаёт target_type, поэтому шлём сырой запрос.
func (b *Bot) createActivityInvite(voiceChannelID string) (string, error) {
	payload := map[string]any{
		"max_age":               0, // бессрочно
		"target_type":           2, // EMBEDDED_APPLICATION
		"target_application_id": b.clientID,
	}
	body, err := b.session.Request("POST", discordgo.EndpointChannelInvites(voiceChannelID), payload)
	if err != nil {
		return "", err
	}
	var inv struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &inv); err != nil || inv.Code == "" {
		return "", fmt.Errorf("пустой invite code")
	}
	return "https://discord.gg/" + inv.Code, nil
}

// AppCommands возвращает глобальные команды приложения (для диагностики).
func (b *Bot) AppCommands() ([]map[string]any, error) {
	if b.session.State == nil || b.session.State.User == nil {
		return nil, fmt.Errorf("бот не подключён")
	}
	appID := b.session.State.User.ID
	data, err := b.session.Request("GET", discordgo.EndpointApplicationGlobalCommands(appID), nil)
	if err != nil {
		return nil, err
	}
	var cmds []map[string]any
	if err := json.Unmarshal(data, &cmds); err != nil {
		return nil, err
	}
	return cmds, nil
}

// AppInfo возвращает объект приложения (/applications/@me) для диагностики.
func (b *Bot) AppInfo() (map[string]any, error) {
	data, err := b.session.Request("GET", discordgo.EndpointApplication("@me"), nil)
	if err != nil {
		return nil, err
	}
	var app map[string]any
	if err := json.Unmarshal(data, &app); err != nil {
		return nil, err
	}
	return app, nil
}

// ChannelInfo — текстовый канал, в который можно опубликовать игру.
type ChannelInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Guild string `json:"guild"`
}

// TextChannels возвращает текстовые каналы, видимые боту (для выбора в админке).
func (b *Bot) TextChannels() ([]ChannelInfo, error) {
	if b.session.State == nil {
		return nil, fmt.Errorf("бот не подключён")
	}
	var out []ChannelInfo
	for _, g := range b.session.State.Guilds {
		chans := g.Channels
		if len(chans) == 0 {
			// Стейт ещё не наполнен — берём каналы через REST.
			if fetched, err := b.session.GuildChannels(g.ID); err == nil {
				chans = fetched
			}
		}
		guildName := g.Name
		if guildName == "" {
			if gg, err := b.session.Guild(g.ID); err == nil {
				guildName = gg.Name
			}
		}
		for _, c := range chans {
			if c.Type == discordgo.ChannelTypeGuildText {
				out = append(out, ChannelInfo{ID: c.ID, Name: "#" + c.Name, Guild: guildName})
			}
		}
	}
	return out, nil
}

// PublishGame отправляет карточку игры с кнопкой «Присоединиться» в текстовый канал.
// Возвращает ID отправленного сообщения.
func (b *Bot) PublishGame(channelID string, g *store.Game) (string, error) {
	msg, err := b.session.ChannelMessageSendComplex(channelID, &discordgo.MessageSend{
		Embeds:     []*discordgo.MessageEmbed{b.gameEmbed(g)},
		Components: b.gameComponents(g),
	})
	if err != nil {
		return "", err
	}
	return msg.ID, nil
}

// gameEmbed строит карточку игры с сюжетом и списком игроков.
func (b *Bot) gameEmbed(g *store.Game) *discordgo.MessageEmbed {
	players := "—"
	if len(g.Players) > 0 {
		names := make([]string, len(g.Players))
		for i, p := range g.Players {
			names[i] = "• " + p.Name
		}
		players = strings.Join(names, "\n")
	}
	return &discordgo.MessageEmbed{
		Title:       "🎲 Новый поход: " + g.Title,
		Description: "_" + g.Story.Seed + "_\n\n" + g.Story.Narrative(),
		Color:       0xb02e26,
		Fields: []*discordgo.MessageEmbedField{
			{Name: "🎭 Жанр", Value: g.Story.Tone, Inline: true},
			{Name: "🗺️ Место", Value: g.Story.Location, Inline: true},
			{Name: "⚔️ Антагонист", Value: g.Story.Villain, Inline: false},
			{Name: "🌀 Поворот", Value: "||" + g.Story.Twist + "||", Inline: false},
			{Name: "🏆 Награда", Value: g.Story.Reward, Inline: false},
			{Name: fmt.Sprintf("🛡️ Игроки (%d)", len(g.Players)), Value: players, Inline: false},
		},
		Footer: &discordgo.MessageEmbedFooter{Text: "Нажми «Присоединиться» — бот пришлёт тебе ссылку для входа в Activity"},
	}
}

// gameComponents — публичное сообщение содержит ТОЛЬКО кнопку «Присоединиться».
// Личные ссылки на запуск Activity бот присылает в ответ эфемерным сообщением.
func (b *Bot) gameComponents(g *store.Game) []discordgo.MessageComponent {
	return []discordgo.MessageComponent{
		discordgo.ActionsRow{Components: []discordgo.MessageComponent{
			discordgo.Button{
				Label:    "Присоединиться",
				Style:    discordgo.SuccessButton,
				CustomID: "join_game:" + g.ID,
				Emoji:    &discordgo.ComponentEmoji{Name: "✅"},
			},
		}},
	}
}

func (b *Bot) rollEmbed(res *dice.Result) *discordgo.MessageEmbed {
	color := 0x5865f2
	title := fmt.Sprintf("🎲 %s", res.Expression)
	switch res.Crit {
	case "nat20":
		color = 0x2ecc71
		title = "💥 КРИТ! Натуральная 20!"
	case "nat1":
		color = 0xe74c3c
		title = "💀 Провал! Натуральная 1"
	}
	return &discordgo.MessageEmbed{
		Title:       title,
		Description: fmt.Sprintf("**Итог: %d**\n%s", res.Total, res.Summary()),
		Color:       color,
	}
}

func (b *Bot) logRoll(i *discordgo.InteractionCreate, source string, res *dice.Result) {
	user := interactionUser(i)
	if user == nil {
		return
	}
	b.store.AddRoll(store.RollLog{
		ID:         fmt.Sprintf("%s-%d", user.ID, time.Now().UnixNano()),
		UserID:     user.ID,
		Username:   user.Username,
		Source:     source,
		Expression: res.Expression,
		Total:      res.Total,
		Crit:       res.Crit,
		At:         time.Now(),
	})
}

// ── helpers ─────────────────────────────────────────────────────────────

func interactionUser(i *discordgo.InteractionCreate) *discordgo.User {
	if i.Member != nil && i.Member.User != nil {
		return i.Member.User
	}
	return i.User
}

func displayName(u *discordgo.User) string {
	if u.GlobalName != "" {
		return u.GlobalName
	}
	return u.Username
}

func optChannel(i *discordgo.InteractionCreate, name string) string {
	for _, o := range i.ApplicationCommandData().Options {
		if o.Name == name {
			return o.ChannelValue(nil).ID
		}
	}
	return ""
}

func optString(i *discordgo.InteractionCreate, name, def string) string {
	for _, o := range i.ApplicationCommandData().Options {
		if o.Name == name {
			return o.StringValue()
		}
	}
	return def
}

func optInt(i *discordgo.InteractionCreate, name string, def int64) int64 {
	for _, o := range i.ApplicationCommandData().Options {
		if o.Name == name {
			return o.IntValue()
		}
	}
	return def
}

func respond(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed) {
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Embeds: []*discordgo.MessageEmbed{embed}},
	})
}

func respondError(s *discordgo.Session, i *discordgo.InteractionCreate, msg string) {
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "⚠️ " + msg,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	})
}
