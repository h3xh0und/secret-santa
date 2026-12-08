"use strict";
// Secret Santa front end: home (groups saved in this browser), group editor, pass-the-phone reveal.
const $ = (id) => document.getElementById(id);
const el = (tag, props = {}, ...kids) => {
  const e = Object.assign(document.createElement(tag), props);
  for (const k of kids) e.append(k);
  return e;
};
const MINE = "santa.groups";

function mine() {
  try { return JSON.parse(localStorage.getItem(MINE)) || []; } catch { return []; }
}
function remember(g) {
  const list = mine().filter((x) => x.id !== g.id);
  list.unshift({ id: g.id, name: g.name });
  try { localStorage.setItem(MINE, JSON.stringify(list.slice(0, 30))); } catch { /* private mode */ }
}
function forget(id) {
  try { localStorage.setItem(MINE, JSON.stringify(mine().filter((x) => x.id !== id))); } catch { /* ignore */ }
}

async function api(method, path, body) {
  const res = await fetch("/api/groups" + path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "Er ging iets mis");
  return data;
}

let toastTimer;
function toast(msg) {
  const t = $("toast");
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.hidden = true), 2200);
}

function confirmBox(text) {
  return new Promise((resolve) => {
    $("confirm-text").textContent = text;
    $("confirm").hidden = false;
    const done = (v) => { $("confirm").hidden = true; $("confirm-yes").onclick = $("confirm-no").onclick = null; resolve(v); };
    $("confirm-yes").onclick = () => done(true);
    $("confirm-no").onclick = () => done(false);
  });
}

function show(id) {
  for (const s of document.querySelectorAll(".screen")) s.hidden = s.id !== id;
  window.scrollTo(0, 0);
}

/* ---------- decorations ---------- */
function decorate() {
  const lights = document.querySelector(".lights");
  const n = Math.ceil(window.innerWidth / 34);
  for (let i = 0; i < n; i++) lights.append(el("li"));
  const snow = document.querySelector(".snow");
  const flakes = ["❄", "❅", "❆", "•", "•"];
  for (let i = 0; i < 46; i++) {
    const f = el("i", { textContent: flakes[i % flakes.length] });
    f.style.left = Math.random() * 100 + "vw";
    f.style.fontSize = 8 + Math.random() * 18 + "px";
    f.style.animationDuration = 7 + Math.random() * 12 + "s";
    f.style.animationDelay = -Math.random() * 18 + "s";
    f.style.setProperty("--drift", (Math.random() * 120 - 60).toFixed(0) + "px");
    snow.append(f);
  }
}

function confetti() {
  const box = document.querySelector(".confetti");
  const colors = ["#ff2d46", "#22e06b", "#ffd23f", "#ffffff", "#3fb7ff"];
  for (let i = 0; i < 90; i++) {
    const c = el("i");
    c.style.left = Math.random() * 100 + "vw";
    c.style.background = colors[i % colors.length];
    c.style.animationDelay = Math.random() * 0.5 + "s";
    c.style.setProperty("--dx", (Math.random() * 240 - 120).toFixed(0) + "px");
    c.style.setProperty("--rot", (Math.random() * 1440 - 720).toFixed(0) + "deg");
    box.append(c);
  }
  setTimeout(() => box.replaceChildren(), 3500);
}

/* ---------- home ---------- */
function renderHome() {
  document.title = "Secret Santa";
  show("home");
  const list = mine();
  $("mine-card").hidden = list.length === 0;
  $("mine").replaceChildren(...list.map((g) =>
    el("li", {}, el("a", { href: "/g/" + g.id, textContent: "🎁 " + g.name }), el("span", { className: "meta", textContent: "›" }))));
}

$("new-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const g = await api("POST", "", { name: $("new-name").value, people: [], exclusions: [] });
    remember(g);
    go("/g/" + g.id);
  } catch (err) { toast(err.message); }
});

/* ---------- group editor ---------- */
let group = null;

function setError(msg) {
  $("error").textContent = msg || "";
  $("error").hidden = !msg;
}

async function save(patch) {
  const body = { name: group.name, people: group.people, exclusions: group.exclusions, ...patch };
  try {
    group = await api("PUT", "/" + group.id, body);
    remember(group);
    setError("");
  } catch (err) { setError(err.message); }
  renderGroup();
}

function renderGroup() {
  const g = group;
  document.title = g.name + " · Secret Santa";
  if (document.activeElement !== $("g-name")) $("g-name").value = g.name;
  $("drawn").hidden = !g.drawn;
  $("editor").hidden = g.drawn;
  if (g.drawn) {
    const seen = g.revealed.length, all = g.order.length;
    $("drawn-info").textContent = seen === all ? `Iedereen (${all}) weet het al. 🎉` : `${seen} van ${all} Santa's weten het al.`;
    $("continue").textContent = seen === all ? "Iemand vergeten? 🎅" : "Geef de telefoon door 📱";
    return;
  }
  $("count").textContent = g.people.length ? `(${g.people.length})` : "";
  $("people").replaceChildren(...g.people.map((p) => {
    const x = el("button", { className: "x", type: "button", textContent: "✕", ariaLabel: p + " verwijderen" });
    x.onclick = () => save({
      people: g.people.filter((q) => q !== p),
      exclusions: g.exclusions.filter((e) => e[0] !== p && e[1] !== p),
    });
    return el("li", {}, p, x);
  }));
  for (const id of ["ex-a", "ex-b"]) {
    const cur = $(id).value;
    $(id).replaceChildren(el("option", { value: "", textContent: "Kies…" }),
      ...g.people.map((p) => el("option", { value: p, textContent: p })));
    if (g.people.includes(cur)) $(id).value = cur;
  }
  $("excl").replaceChildren(...g.exclusions.map((e) => {
    const x = el("button", { className: "x", type: "button", textContent: "✕", ariaLabel: "Verwijderen" });
    x.onclick = () => save({ exclusions: g.exclusions.filter((f) => f !== e) });
    return el("li", {}, el("span", { textContent: `${e[0]} ❤ ${e[1]}` }), x);
  }));
  $("draw").disabled = g.people.length < 2;
}

async function openGroup(id) {
  try {
    group = await api("GET", "/" + id);
  } catch (err) {
    forget(id);
    toast(err.message);
    go("/");
    return;
  }
  remember(group);
  show("group");
  setError("");
  renderGroup();
}

$("g-name").addEventListener("change", () => save({ name: $("g-name").value }));
$("add-form").addEventListener("submit", (e) => {
  e.preventDefault();
  const names = $("add-name").value.split(",").map((s) => s.trim()).filter(Boolean);
  $("add-name").value = "";
  $("add-name").focus();
  if (names.length) save({ people: [...group.people, ...names] });
});
$("ex-add").addEventListener("click", () => {
  const a = $("ex-a").value, b = $("ex-b").value;
  if (!a || !b || a === b) { toast("Kies twee verschillende namen"); return; }
  $("ex-a").value = $("ex-b").value = "";
  save({ exclusions: [...group.exclusions, [a, b]] });
});
$("draw").addEventListener("click", async () => {
  try {
    group = await api("POST", "/" + group.id + "/draw");
    setError("");
    confetti();
    startPass();
  } catch (err) { setError(err.message); }
});
$("continue").addEventListener("click", startPass);
$("links-btn").addEventListener("click", () => go("/g/" + group.id + "/links"));
$("redo").addEventListener("click", async () => {
  if (group.revealed.length && !(await confirmBox("De trekking wissen? Wie zijn naam al zag, moet opnieuw kijken."))) return;
  try { group = await api("POST", "/" + group.id + "/reset"); } catch (err) { toast(err.message); }
  renderGroup();
});
$("share").addEventListener("click", async () => {
  const url = location.origin + "/g/" + group.id;
  try {
    if (navigator.share) await navigator.share({ title: group.name, url });
    else { await navigator.clipboard.writeText(url); toast("Link gekopieerd 🎄"); }
  } catch { /* cancelled */ }
});
$("delete").addEventListener("click", async () => {
  if (!(await confirmBox(`Groep "${group.name}" verwijderen?`))) return;
  try { await api("DELETE", "/" + group.id); } catch (err) { toast(err.message); return; }
  forget(group.id);
  go("/");
});

/* ---------- pass the phone ---------- */
let current = null;

function remaining() {
  return group.order.filter((p) => !group.revealed.includes(p));
}

function startPass() {
  show("pass");
  nextSanta();
}

function nextSanta(pick) {
  const left = remaining();
  $("result").hidden = true;
  $("pick").hidden = true;
  $("again-pick").hidden = true;
  if (!left.length) {
    $("handover").hidden = true;
    $("finale").hidden = false;
    confetti();
    return;
  }
  $("finale").hidden = true;
  $("handover").hidden = false;
  current = pick && left.includes(pick) ? pick : left[0];
  $("who").textContent = current;
  const done = group.order.length - left.length;
  $("progress").textContent = `Santa ${done + 1} van ${group.order.length}`;
  $("other").hidden = left.length < 2;
}

async function reveal(giver) {
  try {
    const r = await api("POST", "/" + group.id + "/reveal", { giver });
    group = r.group;
    $("handover").hidden = true;
    $("finale").hidden = true;
    $("res-giver").textContent = "🎅 " + r.giver;
    $("res-receiver").textContent = r.receiver;
    $("result").hidden = false;
    confetti();
  } catch (err) { toast(err.message); }
}

function pickList(target, names, onPick) {
  target.replaceChildren(...names.map((p) => {
    const b = el("button", { type: "button", textContent: p });
    b.onclick = () => onPick(p);
    return el("li", {}, b);
  }));
  target.hidden = !target.hidden;
}

$("reveal").addEventListener("click", () => reveal(current));
$("next").addEventListener("click", () => {
  $("res-receiver").textContent = "";
  nextSanta();
});
$("other").addEventListener("click", () =>
  pickList($("pick"), remaining().filter((p) => p !== current), (p) => nextSanta(p)));
$("again").addEventListener("click", () =>
  pickList($("again-pick"), group.order, async (p) => {
    if (await confirmBox(`Ben jij echt ${p}? Geen gespiek! 👀`)) reveal(p);
  }));
$("stop").addEventListener("click", () => go("/g/" + group.id));
$("done").addEventListener("click", () => go("/g/" + group.id));

/* ---------- personal links (organiser) ---------- */
const fmtTime = (t) => new Date(t).toLocaleString("nl-BE", { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

async function openLinks(id) {
  try {
    if (!group || group.id !== id) group = await api("GET", "/" + id);
    const links = await api("GET", "/" + id + "/links");
    remember(group);
    document.title = group.name + " · links";
    show("links");
    $("link-list").replaceChildren(...links.map((l) => {
      const url = location.origin + "/r/" + l.token;
      const status = el("span", { className: "meta", textContent: l.opened ? "✓ geopend " + fmtTime(l.opened) : "nog niet geopend" });
      const btn = el("button", { className: "btn btn-gold", type: "button", textContent: navigator.share ? "Deel 📤" : "Kopieer 📋" });
      btn.onclick = async () => {
        const text = `Hoi ${l.name}! 🎅 Hier is jouw persoonlijke Secret Santa link voor "${group.name}". Alleen voor jou, niet doorsturen:`;
        try {
          if (navigator.share) await navigator.share({ text, url });
          else { await navigator.clipboard.writeText(text + " " + url); toast("Gekopieerd voor " + l.name + " 🎄"); }
        } catch { /* cancelled */ }
      };
      return el("li", {}, el("div", {}, el("strong", { textContent: l.name }), el("br"), status), btn);
    }));
  } catch (err) {
    toast(err.message);
    go("/g/" + id);
  }
}
$("links-back").addEventListener("click", () => go("/g/" + group.id));

/* ---------- personal link (participant) ---------- */
// The page itself holds no name; the reveal is a POST, so link previews cannot spoil it.
function openMyLink(token) {
  document.title = "Secret Santa";
  show("mylink");
  $("ml-ask").hidden = false;
  $("ml-result").hidden = true;
  $("ml-reveal").onclick = async () => {
    try {
      const res = await fetch("/api/links/" + token + "/reveal", { method: "POST" });
      const r = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(r.error || "Er ging iets mis");
      $("ml-giver").textContent = "🎅 " + r.giver;
      $("ml-receiver").textContent = r.receiver;
      $("ml-warn").hidden = !r.opened_before;
      $("ml-warn").textContent = r.opened_before
        ? `Let op: deze link werd al geopend op ${fmtTime(r.opened_before)}. Was jij dat niet? Laat het de organisator weten.` : "";
      $("ml-ask").hidden = true;
      $("ml-result").hidden = false;
      confetti();
    } catch (err) { toast(err.message); }
  };
  $("ml-hide").onclick = () => { $("ml-receiver").textContent = ""; openMyLink(token); };
}

/* ---------- routing ---------- */
function route() {
  const path = location.pathname;
  let m;
  if ((m = path.match(/^\/r\/([A-Za-z0-9_-]{10,40})$/))) openMyLink(m[1]);
  else if ((m = path.match(/^\/g\/([A-Za-z0-9_-]{10,40})\/links$/))) openLinks(m[1]);
  else if ((m = path.match(/^\/g\/([A-Za-z0-9_-]{10,40})$/))) openGroup(m[1]);
  else renderHome();
}
function go(path) {
  history.pushState(null, "", path);
  route();
}
window.addEventListener("popstate", route);
decorate();
route();
