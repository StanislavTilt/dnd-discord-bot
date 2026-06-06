// Discord Activity: анимированный бросок кубиков D&D 2024.
// Работает и внутри Discord (через Embedded App SDK), и в обычном браузере (dev-режим).

const $ = (id) => document.getElementById(id);

const state = {
  user: { id: "dev", name: "Гость" },
  mode: "normal",
  rolling: false,
};

// Внутри Discord activity грузится с query-параметрами frame_id/instance_id.
function isEmbedded() {
  const p = new URLSearchParams(location.search);
  return p.has("frame_id") || p.has("instance_id");
}

// ── Инициализация Discord SDK ─────────────────────────────────────────────
// clientId приходит с сервера (/api/content). Внутри Discord — реальная
// авторизация; в обычном браузере — dev-режим.
async function initDiscord(clientId) {
  const SDK = window.DiscordSDK;
  const embedded = isEmbedded();

  if (!embedded || !SDK || !clientId) {
    // Не внутри Discord (или SDK/clientId недоступны) → dev-режим в браузере.
    setUser({ id: "dev-" + Math.floor(Math.random() * 1000), name: guestName() });
    setStatus(false, embedded ? "Discord (без авторизации)" : "браузер · dev");
    return;
  }

  try {
    const sdk = new SDK(clientId);
    await sdk.ready();
    const { code } = await sdk.commands.authorize({
      client_id: clientId,
      response_type: "code",
      state: "",
      prompt: "none",
      scope: ["identify", "rpc.activities.write"],
    });
    const res = await fetch("/api/discord/token", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code }),
    });
    const { access_token } = await res.json();
    const auth = await sdk.commands.authenticate({ access_token });
    setUser({
      id: auth.user.id,
      name: auth.user.global_name || auth.user.username,
    });
    setStatus(true, "в Discord");
  } catch (e) {
    console.warn("Discord SDK init failed:", e);
    setUser({ id: "dev", name: guestName() });
    setStatus(false, "Discord · ошибка авторизации");
  }
}

function guestName() {
  const names = ["Странник", "Бард", "Плут", "Маг", "Воин", "Друид"];
  return names[Math.floor(Math.random() * names.length)] + "-" + Math.floor(Math.random() * 99);
}

function setUser(u) {
  state.user = u;
  $("user-name").textContent = u.name;
}
function setStatus(online, label) {
  $("status-dot").classList.toggle("online", online);
  $("user-name").textContent = `${state.user.name} · ${label}`;
}

// ── Загрузка контента (пресеты/настройки) ────────────────────────────────
async function loadContent() {
  try {
    const res = await fetch("/api/content");
    const c = await res.json();
    $("activity-name").textContent = c.activityName || "D&D 2024";
    $("welcome").textContent = c.welcomeMessage || "";
    document.title = c.activityName || "D&D 2024";
    renderPresets(c.presets || []);
    return c;
  } catch (e) {
    console.error("content:", e);
    return null;
  }
}

function renderPresets(presets) {
  const box = $("presets");
  box.innerHTML = "";
  presets.forEach((p) => {
    const el = document.createElement("button");
    el.className = "preset";
    el.innerHTML = `<span class="emoji">${p.icon || "🎲"}</span><span>${p.label}</span>`;
    el.addEventListener("click", () => roll(p.expr));
    box.appendChild(el);
  });
}

// ── Бросок ────────────────────────────────────────────────────────────────
async function roll(expr) {
  if (state.rolling) return;
  let finalExpr = expr;
  // Применяем режим только к чистому d20.
  if (/^1?d20$/i.test(expr.trim())) {
    if (state.mode === "adv") finalExpr = "2d20kh1";
    if (state.mode === "dis") finalExpr = "2d20kl1";
  }

  state.rolling = true;
  startRollAnimation();

  let res;
  try {
    const r = await fetch("/api/roll", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ expr: finalExpr, username: state.user.name, userId: state.user.id }),
    });
    res = await r.json();
    if (res.error) throw new Error(res.error);
  } catch (e) {
    stopRollAnimation();
    showDetail("⚠️ " + e.message, true);
    state.rolling = false;
    return;
  }

  // Дать анимации докрутиться.
  await sleep(820);
  applyResult(res);
  state.rolling = false;
  refreshFeed();
}

function startRollAnimation() {
  const die = $("die");
  die.className = "die d20 rolling";
  // мелькающие числа во время кручения
  const valEl = $("die-value");
  state._spin = setInterval(() => {
    valEl.textContent = 1 + Math.floor(Math.random() * 20);
  }, 70);
}
function stopRollAnimation() {
  clearInterval(state._spin);
  $("die").className = "die d20";
}

function applyResult(res) {
  clearInterval(state._spin);
  const die = $("die");
  const valEl = $("die-value");

  // Значение на грани кубика: для d20 показываем натуральный бросок.
  let face = res.total;
  if (res.groups && res.groups.length === 1) {
    const live = res.groups[0].dice.find((d) => !d.dropped);
    if (live) face = live.value;
  }
  valEl.textContent = face;

  die.className = "die d20";
  if (res.crit === "nat20") {
    die.classList.add("nat20");
    fireCrit("20");
  } else if (res.crit === "nat1") {
    die.classList.add("nat1");
    fireCrit("1");
  }

  const total = $("result-total");
  total.textContent = res.total;
  total.classList.remove("bump"); void total.offsetWidth; total.classList.add("bump");

  showDetail(summary(res), false);
}

function summary(res) {
  const parts = (res.groups || []).map((g) => {
    const dice = g.dice
      .map((d) => (d.dropped ? `<span class="drop">${d.value}</span>` : d.value))
      .join(", ");
    return `${g.notation} [${dice}]`;
  });
  let s = parts.join(" + ");
  if (res.modifier) s += ` ${res.modifier > 0 ? "+" : ""}${res.modifier}`;
  return s || "—";
}

function showDetail(text, isError) {
  const el = $("result-detail");
  el.innerHTML = text;
  el.style.color = isError ? "var(--red-glow)" : "var(--muted)";
}

// ── Эффекты крита ─────────────────────────────────────────────────────────
function fireCrit(kind) {
  const flash = $("crit-flash");
  flash.className = kind === "20" ? "fire-20" : "fire-1";
  setTimeout(() => (flash.className = ""), 900);
  if (kind === "20") burstSparks();
}

function burstSparks() {
  const arena = $("arena").getBoundingClientRect();
  const cx = arena.left + arena.width / 2;
  const cy = arena.top + arena.height / 2;
  for (let i = 0; i < 24; i++) {
    const s = document.createElement("div");
    s.className = "spark";
    const angle = (Math.PI * 2 * i) / 24;
    const dist = 120 + Math.random() * 120;
    s.style.left = cx + "px";
    s.style.top = cy + "px";
    s.style.setProperty("--dx", Math.cos(angle) * dist + "px");
    s.style.setProperty("--dy", Math.sin(angle) * dist + "px");
    document.body.appendChild(s);
    setTimeout(() => s.remove(), 950);
  }
}

// ── Текущий поход + гейт создания персонажа ───────────────────────────────
let RULES = null;
let sheetBuiltFor = null; // id игры, для которой уже построена форма

async function refreshCampaign() {
  try {
    const res = await fetch("/api/game/current?playerId=" + encodeURIComponent(state.user.id));
    const g = await res.json();
    const box = $("campaign");
    const overlay = $("sheet-overlay");

    if (!g.active) {
      box.classList.add("hidden");
      overlay.classList.add("hidden");
      return;
    }
    state.gameId = g.id;

    if (!g.hasSheet) {
      // Сюжет ещё скрыт — показываем форму листа персонажа.
      box.classList.add("hidden");
      overlay.classList.remove("hidden");
      if (sheetBuiltFor !== g.id) {
        await buildSheet(g);
        sheetBuiltFor = g.id;
      }
      return;
    }

    // Лист заполнен — показываем сюжет.
    overlay.classList.add("hidden");
    box.classList.remove("hidden");
    $("campaign-title").textContent = g.title;
    $("campaign-seed").textContent = "« " + (g.story?.seed || "") + " »";
    $("campaign-text").textContent = g.narrative || "";
    const players = (g.players || []).map((p) => p.name).join(", ");
    $("campaign-players").textContent = players ? "🛡️ " + players : "";
  } catch (e) {
    /* ignore */
  }
}

// Построить форму листа персонажа из правил админки.
async function buildSheet(game) {
  if (!RULES) RULES = await fetch("/api/rules").then((r) => r.json());
  const { rules, abilities, classes, species } = RULES;

  $("sheet-game-title").textContent = "«" + (game.title || "") + "»";

  // Вид и класс.
  $("sheet-species").innerHTML = species.map((x) => `<option>${x}</option>`).join("");
  $("sheet-class").innerHTML = classes.map((c) => `<option>${c.name}</option>`).join("");

  // Характеристики: по селекту на каждую, значения из стандартного набора.
  const arr = rules.standardArray || [15, 14, 13, 12, 10, 8];
  $("sheet-abilities").innerHTML = abilities
    .map(
      (a) => `<div class="abil-cell"><span>${a.name}</span>
      <select name="ab_${a.key}">
        <option value="">—</option>
        ${arr.map((v) => `<option value="${v}">${v}</option>`).join("")}
      </select></div>`
    )
    .join("");
  // Запрещаем выбрать одно значение дважды: занятые числа гаснут в других списках.
  $("sheet-abilities").querySelectorAll("select").forEach((s) =>
    s.addEventListener("change", () => syncAbilities(arr)));
  syncAbilities(arr);

  // Чипы выбора.
  renderChips("sheet-weapons", rules.weapons);
  renderChips("sheet-armor", rules.armor);
  renderChips("sheet-items", rules.items);
  renderChips("sheet-languages", rules.languages);
  renderChips("sheet-perks", rules.perks);

  // Лимит перков зависит от вида.
  const speciesSel = $("sheet-species");
  const updatePerkLimit = () => {
    const limit = (rules.perksBySpecies || {})[speciesSel.value] || 0;
    $("perk-hint").textContent = `можно выбрать: ${limit}`;
    enforcePerkLimit(limit);
  };
  speciesSel.addEventListener("change", updatePerkLimit);
  updatePerkLimit();
}

// Синхронизация характеристик: гасит уже занятые значения и показывает остаток.
function syncAbilities(arr) {
  const selects = [...$("sheet-abilities").querySelectorAll("select")];
  const needed = {};
  arr.forEach((v) => (needed[v] = (needed[v] || 0) + 1));

  // Отключаем в каждом списке те значения, что уже заняты в других списках.
  selects.forEach((sel) => {
    [...sel.options].forEach((opt) => {
      if (!opt.value) return;
      const v = Number(opt.value);
      const usedElsewhere = selects.filter((o) => o !== sel && Number(o.value) === v).length;
      opt.disabled = usedElsewhere >= (needed[v] || 0);
    });
  });

  // Считаем, что ещё не распределено.
  const chosen = {};
  selects.forEach((s) => { if (s.value) chosen[s.value] = (chosen[s.value] || 0) + 1; });
  const remaining = [];
  Object.keys(needed).forEach((v) => {
    for (let i = 0; i < needed[v] - (chosen[v] || 0); i++) remaining.push(Number(v));
  });
  remaining.sort((a, b) => b - a);

  const hint = $("array-hint");
  if (remaining.length) {
    hint.textContent = "осталось распределить: " + remaining.join(", ");
    hint.style.color = "var(--muted)";
  } else {
    hint.textContent = "✓ все характеристики распределены";
    hint.style.color = "var(--green)";
  }
}

function renderChips(containerId, list) {
  const box = $(containerId);
  box.innerHTML = "";
  (list || []).forEach((label) => {
    const el = document.createElement("span");
    el.className = "chip";
    el.textContent = label;
    el.addEventListener("click", () => {
      if (el.classList.contains("disabled")) return;
      el.classList.toggle("on");
      if (containerId === "sheet-perks") {
        const limit = (RULES.rules.perksBySpecies || {})[$("sheet-species").value] || 0;
        enforcePerkLimit(limit);
      }
    });
    box.appendChild(el);
  });
}

// Не давать выбрать больше перков, чем разрешено виду.
function enforcePerkLimit(limit) {
  const chips = [...$("sheet-perks").querySelectorAll(".chip")];
  const chosen = chips.filter((c) => c.classList.contains("on"));
  // Если выбрано больше лимита (после смены вида) — снять лишние.
  chosen.slice(limit).forEach((c) => c.classList.remove("on"));
  const nowChosen = chips.filter((c) => c.classList.contains("on")).length;
  chips.forEach((c) => {
    c.classList.toggle("disabled", !c.classList.contains("on") && nowChosen >= limit);
  });
}

function chosenChips(containerId) {
  return [...$(containerId).querySelectorAll(".chip.on")].map((c) => c.textContent);
}

// Отправка листа персонажа.
$("sheet-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const err = $("sheet-error");
  err.textContent = "";

  // Характеристики: собрать значения и проверить, что они — перестановка
  // стандартного набора (каждое значение использовано ровно один раз).
  const abilities = {};
  const used = [];
  for (const sel of f.querySelectorAll('[name^="ab_"]')) {
    const v = parseInt(sel.value, 10);
    if (!v) { err.textContent = "Распредели все значения характеристик"; return; }
    abilities[sel.name.slice(3)] = v;
    used.push(v);
  }
  const arr = [...(RULES.rules.standardArray || [])].sort((a, b) => a - b);
  if (JSON.stringify([...used].sort((a, b) => a - b)) !== JSON.stringify(arr)) {
    err.textContent = "Каждое значение из набора нужно использовать ровно один раз";
    return;
  }

  const payload = {
    gameId: state.gameId,
    playerId: state.user.id,
    name: f.name.value.trim(),
    age: parseInt(f.age.value, 10) || 0,
    species: f.species.value,
    class: f.class.value,
    abilities,
    perks: chosenChips("sheet-perks"),
    weapons: chosenChips("sheet-weapons"),
    armor: chosenChips("sheet-armor"),
    items: chosenChips("sheet-items"),
    languages: chosenChips("sheet-languages"),
    backstory: f.backstory.value.trim(),
  };

  try {
    const res = await fetch("/api/sheet", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || "ошибка");
    // Успех — закрываем форму и раскрываем сюжет.
    $("sheet-overlay").classList.add("hidden");
    state.user.name = payload.name; // имя персонажа становится отображаемым
    refreshCampaign();
    refreshFeed();
  } catch (e2) {
    err.textContent = "⚠️ " + e2.message;
  }
});

// ── Лента ──────────────────────────────────────────────────────────────────
async function refreshFeed() {
  try {
    const res = await fetch("/api/feed");
    const rolls = await res.json();
    const list = $("feed-list");
    list.innerHTML = "";
    rolls.forEach((r) => {
      const li = document.createElement("li");
      if (r.crit === "nat20") li.classList.add("c20");
      if (r.crit === "nat1") li.classList.add("c1");
      const tag = r.crit === "nat20" ? " 💥" : r.crit === "nat1" ? " 💀" : "";
      li.innerHTML = `<span class="who">${escapeHtml(r.username)}</span>
        <span><span style="opacity:.6">${escapeHtml(r.expression)}</span> →
        <span class="val">${r.total}${tag}</span></span>`;
      list.appendChild(li);
    });
  } catch (e) {
    /* ignore */
  }
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// ── Обработчики UI ──────────────────────────────────────────────────────────
$("roll-btn").addEventListener("click", () => {
  const expr = $("expr-input").value.trim() || "1d20";
  roll(expr);
});
$("expr-input").addEventListener("keydown", (e) => {
  if (e.key === "Enter") $("roll-btn").click();
});
document.querySelectorAll(".adv-btn").forEach((b) => {
  b.addEventListener("click", () => {
    document.querySelectorAll(".adv-btn").forEach((x) => x.classList.remove("active"));
    b.classList.add("active");
    state.mode = b.dataset.mode;
  });
});

// ── Старт ───────────────────────────────────────────────────────────────────
(async () => {
  const content = await loadContent();
  await initDiscord(content && content.clientId);
  refreshFeed();
  refreshCampaign();
  setInterval(refreshFeed, 5000);
  setInterval(refreshCampaign, 8000);
})();
