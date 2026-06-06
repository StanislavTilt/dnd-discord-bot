// Админ-панель D&D Activity: вход, дашборд, настройки, история, персонажи.
const $ = (s) => document.querySelector(s);
const api = (path, opts = {}) =>
  fetch("/api" + path, {
    headers: { "Content-Type": "application/json" },
    ...opts,
  }).then(async (r) => {
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const e = new Error(data.error || "ошибка " + r.status);
      e.status = r.status;
      throw e;
    }
    return data;
  });

const ABILS = [
  ["str", "Сил"], ["dex", "Лов"], ["con", "Тел"],
  ["int", "Инт"], ["wis", "Муд"], ["cha", "Хар"],
];

// ── Навигация ──────────────────────────────────────────────────────────────
// Вход не требуется — панель открыта целиком.
const PROTECTED = new Set();
const LOADERS = {
  dashboard: loadDashboard, settings: loadSettings, games: loadGames,
  rules: loadRules, logs: loadLogs, rolls: loadRolls, characters: loadCharacters,
};
let pendingTab = null;

// Панель открывается сразу, без входа.
function openApp(tab = "dashboard") {
  $("#login-screen").classList.add("hidden");
  $("#app").classList.remove("hidden");
  activateTab(tab);
}
function showLogin() { $("#login-screen").classList.remove("hidden"); $("#app").classList.add("hidden"); }

function activateTab(tab) {
  document.querySelectorAll(".nav-item").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
  document.querySelectorAll(".tab").forEach((t) => t.classList.add("hidden"));
  $("#tab-" + tab).classList.remove("hidden");
  const loader = LOADERS[tab];
  if (loader) {
    loader().catch((err) => {
      // Защищённая вкладка без входа — показываем форму логина.
      if (err.status === 401 && PROTECTED.has(tab)) {
        pendingTab = tab;
        showLogin();
      }
    });
  }
}

document.querySelectorAll(".nav-item").forEach((btn) => {
  btn.addEventListener("click", () => activateTab(btn.dataset.tab));
});

$("#login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  $("#login-error").textContent = "";
  try {
    await api("/admin/login", {
      method: "POST",
      body: JSON.stringify({ user: $("#login-user").value, pass: $("#login-pass").value }),
    });
    openApp(pendingTab || "dashboard");
    pendingTab = null;
  } catch (err) {
    $("#login-error").textContent = err.message;
  }
});

$("#logout-btn").addEventListener("click", async () => {
  await api("/admin/logout", { method: "POST" }).catch(() => {});
  openApp("dashboard"); // после выхода остаётся доступным управление играми
});

// ── Дашборд ────────────────────────────────────────────────────────────────
async function loadDashboard() {
  const s = await api("/admin/stats");
  $("#stat-cards").innerHTML = `
    <div class="card"><div class="num">${s.totalRolls}</div><div class="label">Всего бросков</div></div>
    <div class="card green"><div class="num">${s.nat20}</div><div class="label">💥 Натуральных 20</div></div>
    <div class="card red"><div class="num">${s.nat1}</div><div class="label">💀 Натуральных 1</div></div>
    <div class="card"><div class="num">${s.characters}</div><div class="label">🛡️ Персонажей</div></div>
    <div class="card"><div class="num">${s.openGames}/${s.games}</div><div class="label">🗺️ Игр (откр./всего)</div></div>`;

  const total = Object.values(s.bySource || {}).reduce((a, b) => a + b, 0) || 1;
  const labels = { bot: "Бот", activity: "Activity" };
  $("#source-bars").innerHTML = Object.entries(s.bySource || {})
    .map(([k, v]) => `
      <div class="bar-row">
        <span class="name">${labels[k] || k}</span>
        <span class="bar-track"><span class="bar-fill" style="width:${(v / total) * 100}%"></span></span>
        <span>${v}</span>
      </div>`).join("") || '<p style="color:var(--muted)">Пока нет данных</p>';
}

// ── Настройки ──────────────────────────────────────────────────────────────
async function loadSettings() {
  const s = await api("/admin/settings");
  const f = $("#settings-form");
  f.activityName.value = s.activityName || "";
  f.welcomeMessage.value = s.welcomeMessage || "";
  f.theme.value = s.theme || "dnd2024";
  f.maxDicePerRoll.value = s.maxDicePerRoll || 100;
  f.critAnimations.checked = !!s.critAnimations;
  f.botEnabled.checked = !!s.botEnabled;
}
$("#settings-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const payload = {
    activityName: f.activityName.value,
    welcomeMessage: f.welcomeMessage.value,
    theme: f.theme.value,
    maxDicePerRoll: parseInt(f.maxDicePerRoll.value, 10),
    critAnimations: f.critAnimations.checked,
    botEnabled: f.botEnabled.checked,
  };
  try {
    await api("/admin/settings", { method: "PUT", body: JSON.stringify(payload) });
    $("#settings-saved").textContent = "✓ Сохранено";
    setTimeout(() => ($("#settings-saved").textContent = ""), 2000);
  } catch (err) {
    $("#settings-saved").textContent = err.message;
  }
});

// ── Игры (походы) ────────────────────────────────────────────────────────────
async function loadGames() {
  const games = await api("/admin/games");
  $("#games-list").innerHTML = games.map((g) => {
    const date = new Date(g.createdAt).toLocaleString("ru-RU");
    const players = (g.players || []).map((p) => p.name).join(", ") || "—";
    const st = g.status === "open" ? "open" : "closed";
    return `<div class="game-card">
      <h3>${esc(g.title)}</h3>
      <div class="seed">« ${esc(g.story?.seed || "")} »</div>
      <div class="narr">${esc(g.story ? narrative(g.story) : "")}</div>
      <div class="meta">
        <span class="status ${st}">${st === "open" ? "открыта" : "закрыта"}</span>
        · ${date} · 🛡️ ${esc(players)}
      </div>
      <div class="actions">
        ${st === "open" ? `<button class="pub" data-id="${g.id}">📢 В чат</button>` : ""}
        ${st === "open" ? `<button class="close" data-id="${g.id}">Закрыть</button>` : ""}
        <button class="del" data-id="${g.id}">Удалить</button>
      </div>
      <div class="pub-box" id="pub-${g.id}"></div>
    </div>`;
  }).join("") || '<p style="color:var(--muted)">Игр пока нет. Создай через бота <code>/newgame</code> или кнопкой выше.</p>';

  $("#games-list").querySelectorAll(".pub").forEach((b) =>
    b.addEventListener("click", () => openPublish(b.dataset.id)));

  $("#games-list").querySelectorAll(".close").forEach((b) =>
    b.addEventListener("click", async () => {
      await api("/admin/games/" + b.dataset.id + "/close", { method: "POST" });
      loadGames();
    }));
  $("#games-list").querySelectorAll(".del").forEach((b) =>
    b.addEventListener("click", async () => {
      if (!confirm("Удалить игру?")) return;
      await api("/admin/games/" + b.dataset.id, { method: "DELETE" });
      loadGames();
    }));
}

function narrative(s) {
  return `${s.hook} Действие разворачивается: ${s.location}. Отряду предстоит ${s.quest}. На пути встанет ${s.villain}.`;
}

// Публикация игры в чат: выбор канала и отправка ботом.
async function openPublish(gameId) {
  const box = $("#pub-" + gameId);
  if (box.dataset.open === "1") { box.innerHTML = ""; box.dataset.open = "0"; return; }
  box.dataset.open = "1";
  box.innerHTML = '<span style="color:var(--muted);font-size:13px">Загрузка каналов…</span>';

  let data;
  try {
    data = await api("/admin/channels");
  } catch (e) {
    box.innerHTML = `<span class="pub-err">${esc(e.message)}</span>`;
    return;
  }
  if (!data.botOnline || !(data.channels || []).length) {
    box.innerHTML = '<span class="pub-err">Бот не подключён или не видит текстовых каналов. ' +
      'Задай DISCORD_BOT_TOKEN и пригласи бота на сервер.</span>';
    return;
  }
  const opts = data.channels
    .map((c) => `<option value="${esc(c.id)}">${esc(c.name)} — ${esc(c.guild)}</option>`)
    .join("");
  box.innerHTML = `
    <div class="pub-row">
      <select class="pub-select">${opts}</select>
      <button class="pub-send">Отправить</button>
      <span class="pub-status"></span>
    </div>`;
  box.querySelector(".pub-send").addEventListener("click", async () => {
    const channelId = box.querySelector(".pub-select").value;
    const status = box.querySelector(".pub-status");
    status.textContent = "Отправка…";
    try {
      await api("/admin/games/" + gameId + "/publish", {
        method: "POST",
        body: JSON.stringify({ channelId }),
      });
      status.textContent = "✓ Опубликовано";
      status.style.color = "var(--green)";
    } catch (e) {
      status.textContent = "⚠️ " + e.message;
      status.style.color = "#ff6b5e";
    }
  });
}

$("#gen-game").addEventListener("click", async () => {
  await api("/admin/games", { method: "POST" });
  loadGames();
});

// ── Правила создания персонажа ───────────────────────────────────────────────
async function loadRules() {
  const r = await api("/admin/rules");
  const f = $("#rules-form");
  f.standardArray.value = (r.standardArray || []).join(", ");
  f.perks.value = (r.perks || []).join("\n");
  f.weapons.value = (r.weapons || []).join("\n");
  f.armor.value = (r.armor || []).join("\n");
  f.items.value = (r.items || []).join("\n");
  f.languages.value = (r.languages || []).join("\n");

  $("#perks-by-species").innerHTML = Object.entries(r.perksBySpecies || {})
    .map(([sp, n]) => `<div class="species-row"><span>${esc(sp)}</span>
      <input type="number" min="0" max="10" data-species="${esc(sp)}" value="${n}" /></div>`)
    .join("");
}

$("#rules-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const lines = (v) => v.split("\n").map((x) => x.trim()).filter(Boolean);
  const perksBySpecies = {};
  $("#perks-by-species").querySelectorAll("input[data-species]").forEach((inp) => {
    perksBySpecies[inp.dataset.species] = parseInt(inp.value, 10) || 0;
  });
  const payload = {
    perksBySpecies,
    standardArray: f.standardArray.value.split(",").map((x) => parseInt(x.trim(), 10)).filter((x) => !isNaN(x)),
    perks: lines(f.perks.value),
    weapons: lines(f.weapons.value),
    armor: lines(f.armor.value),
    items: lines(f.items.value),
    languages: lines(f.languages.value),
  };
  try {
    await api("/admin/rules", { method: "PUT", body: JSON.stringify(payload) });
    $("#rules-saved").textContent = "✓ Сохранено";
    setTimeout(() => ($("#rules-saved").textContent = ""), 2000);
  } catch (err) {
    $("#rules-saved").textContent = err.message;
  }
});

// ── Логи и диагностика ───────────────────────────────────────────────────────
let logsTimer = null;

async function loadLogs() {
  await renderDiagnostics();
  await renderLogs();
  // Автообновление, пока открыта вкладка логов.
  clearInterval(logsTimer);
  logsTimer = setInterval(() => {
    const onLogs = !$("#tab-logs").classList.contains("hidden");
    const auto = $("#logs-auto").checked;
    if (onLogs && auto) { renderLogs(); renderDiagnostics(); }
    else if (!onLogs) clearInterval(logsTimer);
  }, 3000);
}

async function renderDiagnostics() {
  let d;
  try { d = await api("/admin/diagnostics"); } catch { return; }
  const yn = (b) => `<span class="v ${b ? "ok" : "bad"}">${b ? "да" : "нет"}</span>`;
  const items = [
    ["Бот подключён", yn(d.botConnected)],
    ["Каналов видит", `<span class="v ${d.channelCount > 0 ? "ok" : "bad"}">${d.channelCount ?? 0}</span>`],
    ["Activities включены", yn(d.activitiesEnabled)],
    ["Команда входа (entry point)", yn(d.hasEntryPoint)],
    ["PUBLIC_URL по HTTPS", yn(d.httpsPublic)],
    ["CLIENT_ID задан", yn(d.clientIdSet)],
    ["OAuth настроен", yn(d.oauthConfigured)],
    ["LLM (Claude)", yn(d.llmEnabled)],
  ];
  $("#diag").innerHTML = items.map(([k, v]) =>
    `<div class="diag-item"><span class="k">${k}</span>${v}</div>`).join("") +
    `<div class="diag-item" style="grid-column:1/-1"><span class="k">PUBLIC_URL</span><span class="v">${esc(d.publicURL || "")}</span></div>`;
}

async function renderLogs() {
  let logs;
  try { logs = await api("/admin/logs"); } catch { return; }
  const box = $("#log-list");
  const atBottom = box.scrollTop + box.clientHeight >= box.scrollHeight - 30;
  box.innerHTML = logs.map((l) => {
    const t = new Date(l.at).toLocaleTimeString("ru-RU");
    return `<div class="log-line ${l.level}"><span class="t">${t}</span><span class="m">${esc(l.text)}</span></div>`;
  }).join("") || '<span style="color:var(--muted)">Записей пока нет</span>';
  void atBottom;
}

// ── История бросков ─────────────────────────────────────────────────────────
async function loadRolls() {
  const rolls = await api("/admin/rolls");
  $("#rolls-body").innerHTML = rolls.map((r) => {
    const t = new Date(r.at).toLocaleString("ru-RU");
    const crit = r.crit === "nat20" ? '<span class="crit20">💥 20</span>'
      : r.crit === "nat1" ? '<span class="crit1">💀 1</span>' : "—";
    return `<tr>
      <td>${t}</td><td>${esc(r.username)}</td>
      <td><span class="tag ${r.source}">${r.source}</span></td>
      <td>${esc(r.expression)}</td><td><b>${r.total}</b></td><td>${crit}</td>
    </tr>`;
  }).join("") || '<tr><td colspan="6" style="color:var(--muted)">Бросков пока нет</td></tr>';
}

// ── Персонажи ───────────────────────────────────────────────────────────────
let CONTENT = null;
async function ensureContent() {
  if (!CONTENT) CONTENT = await api("/content");
  return CONTENT;
}

async function loadCharacters() {
  const c = await ensureContent();
  // заполнить селекты
  $("#char-class").innerHTML = c.classes.map((x) => `<option>${x.name}</option>`).join("");
  $("#char-species").innerHTML = (c.species || []).map((x) => `<option>${x}</option>`).join("");
  // характеристики
  if (!$("#abils-row").children.length) {
    $("#abils-row").innerHTML = ABILS.map(([k, label]) =>
      `<label class="abil">${label}<input name="ab_${k}" type="number" min="1" max="30" value="10" /></label>`
    ).join("");
  }
  renderCharList();
}

async function renderCharList() {
  const chars = await api("/admin/characters");
  $("#char-list").innerHTML = chars.map((ch) => `
    <div class="char-card">
      <div>
        <div><b>${esc(ch.name)}</b></div>
        <div class="meta">${esc(ch.class || "")} · ${esc(ch.species || "")} · ур. ${ch.level}</div>
        <div class="hp">HP ${ch.hp}/${ch.maxHp}</div>
      </div>
      <div class="actions">
        <button class="edit" data-id="${ch.id}">✏️</button>
        <button class="del" data-id="${ch.id}">🗑️</button>
      </div>
    </div>`).join("") || '<p style="color:var(--muted)">Персонажей пока нет</p>';

  $("#char-list").querySelectorAll(".edit").forEach((b) =>
    b.addEventListener("click", () => editChar(chars.find((c) => c.id === b.dataset.id))));
  $("#char-list").querySelectorAll(".del").forEach((b) =>
    b.addEventListener("click", async () => {
      if (!confirm("Удалить персонажа?")) return;
      await api("/admin/characters/" + b.dataset.id, { method: "DELETE" });
      renderCharList();
    }));
}

function editChar(ch) {
  const f = $("#char-form");
  f.id.value = ch.id;
  f.name.value = ch.name;
  f.class.value = ch.class;
  f.species.value = ch.species;
  f.level.value = ch.level;
  f.hp.value = ch.hp;
  f.maxHp.value = ch.maxHp;
  ABILS.forEach(([k]) => { if (f["ab_" + k]) f["ab_" + k].value = (ch.abilities || {})[k] || 10; });
  window.scrollTo({ top: 0, behavior: "smooth" });
}

$("#char-reset").addEventListener("click", () => $("#char-form").reset() || ($("#char-form").id.value = ""));

$("#char-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const abilities = {};
  ABILS.forEach(([k]) => (abilities[k] = parseInt(f["ab_" + k].value, 10) || 10));
  const payload = {
    id: f.id.value || "",
    name: f.name.value,
    class: f.class.value,
    species: f.species.value,
    level: parseInt(f.level.value, 10) || 1,
    hp: parseInt(f.hp.value, 10) || 0,
    maxHp: parseInt(f.maxHp.value, 10) || 1,
    abilities,
  };
  await api("/admin/characters", { method: "POST", body: JSON.stringify(payload) });
  f.reset(); f.id.value = "";
  renderCharList();
});

function esc(s) {
  return String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
}

openApp("dashboard");
