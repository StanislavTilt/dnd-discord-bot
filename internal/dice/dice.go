// Package dice реализует бросок кубиков D&D: парсинг выражений вида
// "2d20+5", "4d6kh3" (drop lowest), преимущество/помеха и определение крита.
package dice

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Die — один брошенный кубик.
type Die struct {
	Sides   int  `json:"sides"`
	Value   int  `json:"value"`
	Dropped bool `json:"dropped"` // отброшен (например, kh/kl)
}

// Group — группа однотипных кубиков внутри выражения (например "2d6").
type Group struct {
	Notation string `json:"notation"` // "2d6"
	Dice     []Die  `json:"dice"`
	Subtotal int    `json:"subtotal"`
}

// Result — итог броска одного выражения.
type Result struct {
	Expression string  `json:"expression"`
	Groups     []Group `json:"groups"`
	Modifier   int     `json:"modifier"`
	Total      int     `json:"total"`
	// Crit: "nat20" — натуральная 20 на одиночном d20, "nat1" — провал, "" — нет.
	Crit string `json:"crit"`
}

// тип сегмента в выражении
var diceRe = regexp.MustCompile(`(?i)^(\d*)d(\d+)(?:(kh|kl|dh|dl)(\d+))?$`)

// secureIntn возвращает криптослучайное число в [0, n).
func secureIntn(n int) int {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

// rollDie бросает один кубик с заданным числом граней.
func rollDie(sides int) int {
	if sides <= 0 {
		return 0
	}
	return secureIntn(sides) + 1
}

// Roll парсит и вычисляет выражение вида "2d20+1d4+3".
// Поддерживается до 200 кубиков и до 1000 граней — защита от абуза.
func Roll(expr string) (*Result, error) {
	clean := strings.ReplaceAll(strings.ToLower(expr), " ", "")
	if clean == "" {
		return nil, fmt.Errorf("пустое выражение")
	}

	res := &Result{Expression: expr}
	// Разбиваем на сегменты по +/-, сохраняя знак.
	normalized := strings.ReplaceAll(clean, "-", "+-")
	segments := strings.Split(normalized, "+")

	totalDice := 0
	for _, seg := range segments {
		if seg == "" {
			continue
		}
		sign := 1
		if strings.HasPrefix(seg, "-") {
			sign = -1
			seg = seg[1:]
		}
		if seg == "" {
			continue
		}

		// Это просто число-модификатор?
		if n, err := strconv.Atoi(seg); err == nil {
			res.Modifier += sign * n
			continue
		}

		m := diceRe.FindStringSubmatch(seg)
		if m == nil {
			return nil, fmt.Errorf("не понимаю часть выражения: %q", seg)
		}
		count := 1
		if m[1] != "" {
			count, _ = strconv.Atoi(m[1])
		}
		sides, _ := strconv.Atoi(m[2])
		keepMode := m[3]
		keepN, _ := strconv.Atoi(m[4])

		if count < 1 || count > 200 {
			return nil, fmt.Errorf("число кубиков должно быть 1..200")
		}
		if sides < 2 || sides > 1000 {
			return nil, fmt.Errorf("граней должно быть 2..1000")
		}
		totalDice += count
		if totalDice > 200 {
			return nil, fmt.Errorf("слишком много кубиков за один бросок")
		}

		g := Group{Notation: seg}
		for i := 0; i < count; i++ {
			v := rollDie(sides)
			g.Dice = append(g.Dice, Die{Sides: sides, Value: v})
		}
		applyKeepDrop(&g, keepMode, keepN)
		for _, d := range g.Dice {
			if !d.Dropped {
				g.Subtotal += d.Value
			}
		}
		g.Subtotal *= sign
		res.Total += g.Subtotal
		res.Groups = append(res.Groups, g)
	}

	res.Total += res.Modifier
	res.Crit = detectCrit(res)
	return res, nil
}

// applyKeepDrop помечает отброшенные кубики для kh/kl/dh/dl.
func applyKeepDrop(g *Group, mode string, n int) {
	if mode == "" || n <= 0 || n >= len(g.Dice) {
		return
	}
	// индексы, отсортированные по значению
	idx := make([]int, len(g.Dice))
	for i := range idx {
		idx[i] = i
	}
	// сортировка пузырьком — массивы маленькие
	for i := 0; i < len(idx); i++ {
		for j := i + 1; j < len(idx); j++ {
			if g.Dice[idx[j]].Value < g.Dice[idx[i]].Value {
				idx[i], idx[j] = idx[j], idx[i]
			}
		}
	}
	// idx теперь по возрастанию значения
	switch mode {
	case "kh": // оставить n наибольших -> отбросить остальные снизу
		for i := 0; i < len(idx)-n; i++ {
			g.Dice[idx[i]].Dropped = true
		}
	case "kl": // оставить n наименьших
		for i := n; i < len(idx); i++ {
			g.Dice[idx[i]].Dropped = true
		}
	case "dh": // отбросить n наибольших
		for i := len(idx) - n; i < len(idx); i++ {
			g.Dice[idx[i]].Dropped = true
		}
	case "dl": // отбросить n наименьших
		for i := 0; i < n; i++ {
			g.Dice[idx[i]].Dropped = true
		}
	}
}

// detectCrit определяет крит/провал для одиночного d20.
func detectCrit(r *Result) string {
	if len(r.Groups) != 1 {
		return ""
	}
	g := r.Groups[0]
	live := 0
	var val int
	for _, d := range g.Dice {
		if d.Dropped {
			continue
		}
		live++
		val = d.Value
		if d.Sides != 20 {
			return ""
		}
	}
	if live != 1 {
		return ""
	}
	switch val {
	case 20:
		return "nat20"
	case 1:
		return "nat1"
	}
	return ""
}

// RollD20 — удобный хелпер для проверок: преимущество/помеха.
// mode: "normal", "adv" (преимущество), "dis" (помеха).
func RollD20(modifier int, mode string) (*Result, error) {
	switch mode {
	case "adv":
		return Roll(fmt.Sprintf("2d20kh1%+d", modifier))
	case "dis":
		return Roll(fmt.Sprintf("2d20kl1%+d", modifier))
	default:
		return Roll(fmt.Sprintf("1d20%+d", modifier))
	}
}

// Summary форматирует результат в человекочитаемую строку для Discord.
func (r *Result) Summary() string {
	var parts []string
	for _, g := range r.Groups {
		var vals []string
		for _, d := range g.Dice {
			if d.Dropped {
				vals = append(vals, fmt.Sprintf("~~%d~~", d.Value))
			} else {
				vals = append(vals, strconv.Itoa(d.Value))
			}
		}
		parts = append(parts, fmt.Sprintf("%s [%s]", g.Notation, strings.Join(vals, ", ")))
	}
	out := strings.Join(parts, " + ")
	if r.Modifier != 0 {
		out += fmt.Sprintf(" %+d", r.Modifier)
	}
	return out
}
