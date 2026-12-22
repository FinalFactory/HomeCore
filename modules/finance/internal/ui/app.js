import { $, api, esc, fields, notice, run, settings, stamp } from "./skin.js";
const all = (selector) => [...document.querySelectorAll(selector)];
const params = new URLSearchParams(location.search);
let scope = "all",
  view = settings ? "conn" : params.has("tx") ? "tx" : "overview",
  panel = "fints";
let accounts = [],
  connections = [],
  categories = [],
  sessions = [],
  recurring = [],
  overview,
  rows = [],
  next,
  sequence = 0;
const icon = (n) =>
  `<svg class="i" aria-hidden="true"><use href="#i-${n}"/></svg>`;
const money = (n, c = "EUR") =>
  new Intl.NumberFormat("de-DE", { style: "currency", currency: c }).format(
    n / 100,
  );
const amount = (n, c) =>
  `<span class="am ${n > 0 ? "pos" : ""}">${money(n, c)}</span>`;
const badge = (s, c) => `<span class="bd ${c}">${esc(s)}</span>`;
const empty = (text) => `<p class="empty">${text}</p>`;
const options = (items, v) =>
  items
    .map(
      (x) =>
        `<option value="${esc(x.id)}" ${v === x.id ? "selected" : ""}>${esc(x.name)}</option>`,
    )
    .join("");
const scopes = (v) =>
  options(
    ["private", "business", "mixed"].map((id) => ({ id, name: id })),
    v,
  );
const find = (items, id) => items.find((x) => x.id === id);
const field = (label, key, value = "", type = "text", extra = "required") =>
  `<label class="field"><span>${label}</span><input type="${type}" name="${key}" value="${esc(value)}" ${extra} autocomplete="off"></label>`;
const action = (name, label, cls = "", id = "") =>
  `<button type="button" class="btn ${cls}" data-act="${name}" data-id="${esc(id)}">${label}</button>`;

async function load() {
  [accounts, connections, categories, sessions, recurring] = await Promise.all(
    ["accounts", "connections", "categories", "tan-sessions", "recurring"].map(
      (p) => api(p),
    ),
  );
  categories.sort((a, b) => a.name.localeCompare(b.name));
  for (const [id, title, items] of [
    ["#fAcc", "All accounts", accounts],
    ["#fCat", "All categories", categories],
  ]) {
    const sel = $(id);
    sel.innerHTML =
      `<option value="">${title}</option>` + options(items, sel.value);
  }
  await navigate(view);
}
async function navigate(tab) {
  view = tab;
  all(".view").forEach((el) => (el.hidden = el.id !== "v-" + view));
  all("[data-view]").forEach((el) =>
    el.setAttribute("aria-selected", el.dataset.view === view),
  );
  all("[data-scope]").forEach((el) =>
    el.setAttribute("aria-pressed", el.dataset.scope === scope),
  );
  $(".scope").hidden = view === "conn";
  $("#connDot").hidden = !connections.some((c) => c.status !== "active");
  $("#syncBtn").innerHTML = icon("sync") + "<span>Sync now</span>";
  if (view === "tx") return transactions();
  if (view === "conn") return connectionsView();
  const selected = scope;
  const data = await api("overview?scope=" + scope);
  if (scope === selected) {
    overview = data;
    dashboard();
  }
}
function dashboard() {
  const accts = accounts.filter(
    (a) => !a.archived && (scope === "all" || scope === a.scope),
  );
  const active = connections.filter((c) => c.status !== "active");
  $("#banner").innerHTML =
    active
      .map((c) => {
        const tan = sessions.find((x) => x.connection_id === c.id);
        return `<div class="banner ${tan ? "wn" : "dg"}"><div class="ic">${icon(tan ? "phone" : "lock")}</div><div class="grow"><h2>${esc(c.name)} · ${tan ? "pushTAN required" : c.status === "auth_locked" ? "PIN lockout protection" : "Check connection"}</h2><p>${tan ? "Approve the request in your pushTAN app." : esc(c.last_error)}</p></div>${tan ? action("tan", "Confirm pushTAN", "primary", tan.id) : action("configure", "Review credentials", "danger", c.id)}</div>`;
      })
      .join("") ||
    (!accounts.length
      ? `<div class="banner ok"><div class="ic">${icon("bank")}</div><div class="grow"><h2>Connect your first account</h2><p>Sync Sparkasse or PayPal, or import a statement.</p></div>${action("configure", "Add connection", "primary", "fints")}</div>`
      : "");
  const now = new Date(),
    months = Array.from({ length: 6 }, (_, i) =>
      new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - 5 + i, 1))
        .toISOString()
        .slice(0, 7),
    );
  const currency =
    overview.balances.find((b) => b.currency === "EUR")?.currency ||
    overview.balances[0]?.currency ||
    overview.cashflow[0]?.currency ||
    "EUR";
  const flow = months.map(
    (month) =>
      overview.cashflow.find(
        (f) => f.currency === currency && f.month.startsWith(month),
      ) || { income_cents: 0, expense_cents: 0 },
  );
  const max = Math.max(
    1,
    ...flow.flatMap((f) => [f.income_cents, -f.expense_cents]),
  );
  const total =
    overview.balances.find((b) => b.currency === currency)?.balance_cents || 0;
  let sum = total;
  const history = flow
    .toReversed()
    .map((f) => {
      const v = sum;
      sum -= f.income_cents + f.expense_cents;
      return v;
    })
    .reverse();
  const low = Math.min(...history),
    range = Math.max(1, Math.max(...history) - low);
  const line = history
    .map((v, i) => `${i * 40},${52 - (48 * (v - low)) / range}`)
    .join(" ");
  $("#nw").innerHTML =
    `<div class="l"><span class="label">Net worth · ${scope}</span>${(overview.balances.length ? overview.balances : [{ balance_cents: 0, currency }]).map((b) => `<div class="fig">${money(b.balance_cents, b.currency)}</div>`).join("")}
 <svg class="spark" viewBox="0 0 200 60" preserveAspectRatio="none" role="img" aria-label="Estimated balances from net cashflow in ${currency}"><polygon class="ar" points="0,60 ${line} 200,60"/><polyline class="ln" points="${line}"/></svg><div class="axis"><span>${months[0]}</span><span>${currency} · estimated</span><span>Now</span></div></div>
 <div class="accts">${accts.map((a) => `<div class="acct ${a.scope === "business" ? "b" : ""}"><i class="dot"></i><div><b>${esc(a.name)}</b><small>${esc(a.scope)} · ${esc(a.iban?.slice(-4) || a.account_type)}</small></div>${amount(a.current_balance_cents, a.currency)}</div>`).join("") || empty("No accounts in this scope")}</div>`;
  const f = flow.at(-1),
    net = f.income_cents + f.expense_cents;
  $("#cf").innerHTML =
    `<div class="l"><span class="label">Cashflow · ${months.at(-1)}</span><div class="fig ${net > 0 ? "pos" : ""}">${money(net, currency)}</div><div class="io"><div><span><i></i>In</span>${amount(f.income_cents, currency)}</div><div class="o"><span><i></i>Out</span>${amount(f.expense_cents, currency)}</div></div></div><div><div class="bars">${flow.map((v, i) => `<div class="mcol ${i === 5 ? "on" : ""}" title="${money(v.income_cents, currency)} / ${money(v.expense_cents, currency)}"><span class="bw"><i class="bi" style="height:${(100 * v.income_cents) / max}%"></i><i class="bo" style="height:${(-100 * v.expense_cents) / max}%"></i></span>${months[i].slice(-2)}</div>`).join("")}</div><small>${currency} · internal transfers excluded</small></div>`;
  $("#cats").innerHTML =
    `<header><h2>Spending by category</h2><span class="grow"></span><small>This month</small></header>` +
    (overview.categories
      .map((c) => {
        const total = overview.categories
            .filter((x) => x.currency === c.currency)
            .reduce((a, b) => a + b.spent_cents, 0),
          pc = Math.round((c.spent_cents * 100) / total);
        return `<div class="catrow"><div class="n">${esc(c.name)}${c.budget_cents && c.spent_cents > c.budget_cents ? '<small class="over">Over budget</small>' : ""}</div><div class="track"><span class="f" style="background:var(--accent);width:${pc}%"></span></div><span class="v">${money(c.spent_cents, c.currency)}</span><span class="pc">${pc}%</span></div>`;
      })
      .join("") || empty("No booked expenses this month"));
  $("#rec").innerHTML =
    "<header><h2>Upcoming recurring bills</h2></header>" +
    (recurring
      .filter((r) => accts.some((a) => a.id === r.account_id))
      .sort((a, b) => a.next_due.localeCompare(b.next_due))
      .map(
        (r) =>
          `<div class="due"><div class="dt"><b>${r.next_due.slice(8)}</b><small>${r.next_due.slice(5, 7)}</small></div><div><div class="n">${esc(r.name)}</div><span class="m">${r.frequency} ${r.price_change ? badge("Price changed", "wn") : ""}${r.confirmed ? "" : action("confirm", "Confirm", "sm", r.id)}</span></div>${amount(r.expected_amount_cents, r.currency)}</div>`,
      )
      .join("") || empty("No upcoming bills"));
}
async function transactions(more = false) {
  const version = ++sequence;
  const q = new URLSearchParams({
    q: $("#q").value,
    scope,
    account_id: $("#fAcc").value,
    category_id: $("#fCat").value,
    business_relevance: $("#fRel").value,
    untagged: $("#fUn").ariaPressed,
    cursor: more ? next : "",
  });
  const result = await api("transactions?" + q);
  if (version !== sequence) return;
  next = result.next_cursor;
  rows = more ? [...rows, ...result.transactions] : result.transactions;
  $("#fReset").hidden = false;
  $("#qmeta").textContent = rows.length + (next ? "+" : "");
  $("#tbl").innerHTML =
    `<div class="th"><span>Date</span><span>Counterparty · Purpose</span><span class="c-a">Account</span><span class="c-c">Category</span><span>Scope</span><span class="r">Amount</span></div>` +
    (rows
      .map(
        (
          t,
        ) => `<button class="tr" data-act="inspect" data-id="${t.id}"><i class="rail" style="--c:var(--scope-${t.account_scope === "business" ? "business" : "private"})"></i><div class="c-d">${t.booking_date.slice(5)}<br><small>${t.booking_date.slice(0, 4)}</small></div>
 <div class="c-m"><div class="cp"><span>${esc(t.normalized_merchant || t.counterparty_name || "—")}</span></div><div class="pu">${esc(t.purpose)}</div></div><div class="c-a">${esc(find(accounts, t.account_id)?.name)}</div>
 <div class="c-c"><span>${esc(find(categories, t.category_id)?.name || "Untagged")}</span>${t.llm_status === "tagged" ? badge("AI", "ai") : ""}</div><div class="c-b">${badge(t.account_scope, t.account_scope === "business" ? "b" : "p")}${t.business_relevance !== "none" ? badge(t.business_relevance + (t.business_relevance === "split" ? " " + t.business_share_bps / 100 + "%" : ""), "xf") : ""}${t.status === "pending" ? badge("Pending", "wn") : ""}</div><div class="c-amt">${amount(t.amount_cents, t.currency)}${t.fee_cents ? `<small>Fee ${money(t.fee_cents, t.currency)}</small>` : ""}</div></button>`,
      )
      .join("") || empty("No matching transactions"));
  $("#tfoot").innerHTML =
    `${rows.length} transactions ${next ? action("more", "Load more", "sm") : ""}`;
}
async function inspect(id) {
  const t = await api("transactions/" + id);
  const el = $("#insp");
  el.hidden = false;
  el.innerHTML = `<header><div class="row"><small class="grow">${t.booking_date} · ${esc(find(accounts, t.account_id)?.name)}</small>${action("close", icon("x"), "icon")}</div><h2>${esc(t.counterparty_name || "Transaction")}</h2><div class="big">${amount(t.amount_cents, t.currency)}</div><p>${esc(t.purpose)}</p></header>
 <div class="ibody"><div class="row">${badge(t.llm_status + (t.llm_confidence != null ? " · " + Math.round(t.llm_confidence * 100) + "%" : ""), "ai")}${t.possible_prompt_injection ? badge("Possible prompt injection", "dg") : ""}${t.linked_transfer_tx_id ? action("inspect", "Linked transfer", "sm", t.linked_transfer_tx_id) : ""}</div>
 <form id="edit">${field("Merchant", "normalized_merchant", t.normalized_merchant || t.counterparty_name, "text", "")}
 <label>Category<select name="category_id"><option value="">Untagged</option>${options(categories, t.category_id)}</select></label>
 ${field("Tags", "tags", t.tags.join(", "), "text", "")}
 <label>Business relevance<select name="business_relevance" id="relevance">${options(
   ["none", "auto_business", "privateinlage", "privatentnahme", "split"].map(
     (id) => ({ id, name: id }),
   ),
   t.business_relevance,
 )}</select></label>
 ${action("deposit", "Als Privateinlage markieren", "tone", id)}
 <div class="share"><div class="top">Business-Anteil <output id="pct"></output></div><input aria-label="Business-Anteil %" type="range" class="rng" id="bps" min="0" max="10000" step="1" value="${t.business_share_bps ?? 5000}"></div>
 <button class="btn primary">Save changes</button><button name="pin" class="btn">${icon("pin")} Als Regel pinnen</button></form>
 <details><summary>Raw bank metadata</summary><pre>${esc(JSON.stringify(t.raw_payload, null, 2))}</pre></details></div>`;
  const slider = $("#bps");
  function share() {
    const p = slider.value / 100 + "%";
    $("#pct").value = p;
    slider.style.setProperty("--s", p);
  }
  share();
  slider.oninput = () => {
    share();
    $("#relevance").value = "split";
  };
  $("#edit").onsubmit = run(async (e) => {
    const v = fields(e.target);
    v.category_id ||= null;
    v.tags = v.tags
      .split(",")
      .map((x) => x.trim())
      .filter(Boolean);
    v.business_share_bps =
      v.business_relevance === "split" ? Number(slider.value) : null;
    await api("transactions/" + id, "PATCH", v);
    if (e.submitter?.name === "pin") {
      await api("transactions/" + id + "/promote", "POST");
      notice("Rule saved");
    }
    await transactions();
    await inspect(id);
  });
}
function connectionsView() {
  const list = [
    ...connections.map((c) => [
      c.id,
      c.name,
      c.status,
      c.kind === "paypal" ? "card" : "bank",
    ]),
    ["fints", "Sparkasse", "FinTS 3.0", "bank"],
    ["paypal", "PayPal", "API v1", "card"],
    ["import", "Statement import", "CSV · CAMT.053 · MT940", "upload"],
    ["accounts", "Accounts", "Scope & manual accounts", "wallet"],
  ];
  $("#rail").innerHTML = list
    .map(
      ([id, name, state, i]) =>
        `<button class="cc" data-act="configure" data-id="${id}" aria-pressed="${id === panel}"><span class="ic">${icon(i)}</span><b>${esc(name)}</b><span class="st">${esc(state)}</span></button>`,
    )
    .join("");
  if (panel === "import") return importer();
  if (panel === "accounts") return manageAccounts();
  const c = find(connections, panel),
    kind = c?.kind || panel,
    bank = kind === "fints";
  const tan = sessions.find((x) => x.connection_id === panel);
  $("#panel").innerHTML =
    `<header><div class="grow"><h2>${bank ? "Sparkasse · FinTS 3.0" : "PayPal · Transaction Search"}</h2><small>${bank ? "Decoupled pushTAN" : "OAuth 2.0 · Automatic 31-day windows"}</small></div>${c ? badge(c.status, c.status === "active" ? "ok" : "wn") : ""}</header>
 ${c ? `<div class="stat"><div><small>Last sync</small>${c.last_sync_at ? stamp(c.last_sync_at) : "—"}</div><div><small>Failed sign-ins</small>${c.consecutive_auth_failures}</div><div>${tan ? action("tan", "Confirm pushTAN", "tone", tan.id) : c.syncing ? "Syncing…" : c.status === "auth_locked" ? "Sync paused" : action("one", "Sync now", "sm", c.id)}</div></div>` : ""}
 ${c?.last_error ? `<div class="breaker"><h3>${icon("lock")} Sync paused</h3><p>${esc(c.last_error)}</p></div>` : ""}
 <form id="setup" class="pane" autocomplete="off">
 ${bank ? `<div class="steps">${["Bank", "Login", "pushTAN", "Review"].map((x, i) => `<button type="button" data-step="${i}">${x}</button>`).join("")}</div>` : ""}
 <div class="stack" data-page>${bank ? field("Bankleitzahl (BLZ)", "institution_blz", c?.institution_blz, "text", 'required pattern="[0-9]{8}" inputmode="numeric"') + '<div id="lookup" class="note"></div>' + field("FinTS URL · verify with your bank", "fints_url", c?.fints_url, "url") : ""}
 ${field("Connection name", "name", c?.name || (bank ? "Sparkasse" : "PayPal"))}
 <label>Scope for new accounts<select name="scope">${scopes(c?.default_scope)}</select></label></div>
 ${
   bank
     ? `<div class="stack" data-page><div class="cols">${field("Legitimations-ID", "login")}${field("Online banking PIN", "pin", "", "password")}</div>
 ${field("FinTS Produkt-ID", "fints_product_id", c?.fints_product_id)}
 <a href="https://www.fints.org/de/hersteller/produktregistrierung" target="_blank" rel="noopener" title="Register your FinTS product with Deutsche Kreditwirtschaft">DK FinTS product registration ↗</a></div>
 <div class="stack" data-page><label>Approval method<select name="tan_mechanism"><option value="">Automatic · decoupled only</option><option value="921" ${c?.tan_mechanism === "921" ? "selected" : ""}>pushTAN · 921</option></select></label><div class="callout">${icon("phone")} Confirm each request in your bank’s pushTAN app, then resume here.</div></div>
 <div class="stack" data-page><div class="callout wn">${icon("shield")} One rejected login stops sync until you update credentials.</div><p id="review"></p></div>`
     : `<div class="cols">${field("Client ID", "client_id")}${field("Client secret", "client_secret", "", "password")}</div>`
 }
 <div class="row">${bank ? action("back", "Back") + action("next", "Continue", "primary") : ""}<button id="save" class="btn primary">${c?.status === "auth_locked" ? "Update credentials & unlock" : "Save connection"}</button></div>
 </form>`;
  const form = $("#setup");
  let step = 0;
  if (bank) {
    const pages = all("[data-page]");
    const goto = (i) => {
      for (let j = 0; j < i; j++) {
        const invalid = pages[j].querySelector(":invalid");
        if (invalid) {
          goto(j);
          invalid.reportValidity();
          return;
        }
      }
      step = i;
      pages.forEach((p, k) => (p.hidden = k !== i));
      all("[data-step]").forEach((el, k) =>
        el.setAttribute("aria-current", k === i ? "step" : "false"),
      );
      $('[data-act="back"]').hidden = !i;
      $('[data-act="next"]').hidden = i === 3;
      $("#save").hidden = i !== 3;
      const data = fields(form);
      $("#review").textContent =
        `${data.name} · ${data.scope} · ${data.institution_blz} · ${data.fints_url}`;
    };
    goto(0);
    all("[data-step]").forEach(
      (btn) => (btn.onclick = () => goto(Number(btn.dataset.step))),
    );
    $('[data-act="back"]').onclick = () => goto(step - 1);
    $('[data-act="next"]').onclick = () => goto(step + 1);
    const blz = form.elements.institution_blz;
    blz.oninput = async () => {
      const code = blz.value;
      form.elements.fints_url.value = "";
      $("#lookup").textContent = "";
      if (!/^\d{8}$/.test(code)) return;
      const b = await api("banks/lookup?blz=" + code);
      if (blz.value !== code || !form.isConnected) return;
      $("#lookup").textContent = b.name
        ? b.name + " · " + b.bic
        : "Unknown BLZ. Enter the HTTPS address supplied by your bank.";
      form.elements.fints_url.value = b.url || "";
      if (b.name) form.elements.name.value = b.name;
    };
  }
  form.onsubmit = run(async (e) => {
    if (bank && step !== 3) return;
    const body = { kind, ...fields(e.target) };
    const saved = await api(
      c ? "connections/" + c.id : "connections",
      c ? "PUT" : "POST",
      body,
    );
    form.reset();
    panel = saved.id;
    await load();
    notice("Connection saved");
  });
}
function manageAccounts() {
  $("#panel").innerHTML =
    `<h2>Accounts</h2>${accounts.map((a) => `<div class="arow"><b>${esc(a.name)}</b><select aria-label="Account scope" data-account="${a.id}">${scopes(a.scope)}</select></div>`).join("")}
 <h3>Add manual account</h3><form id="manual">${field("Account name", "name")}${field("Currency", "currency", "EUR", "text", 'pattern="[A-Z]{3}" required')}<label>Scope<select name="scope">${scopes()}</select></label><button class="btn primary">Create</button></form>`;
  all("[data-account]").forEach(
    (sel) =>
      (sel.onchange = run(async () => {
        await api("accounts/" + sel.dataset.account, "PATCH", {
          scope: sel.value,
        });
        await load();
      })),
  );
  $("#manual").onsubmit = run(async (e) => {
    await api("accounts", "POST", fields(e.target));
    await load();
  });
}
function importer() {
  const formats = [
    "sparkasse",
    "paypal",
    "steam",
    "unity",
    "stripe",
    "paddle",
    "lemon_squeezy",
    "itch.io",
    "csv",
    "mt940",
    "camt.053",
  ];
  $("#panel").innerHTML =
    `<h2>Statement import</h2>${accounts.length ? "" : action("configure", "Create a destination account", "tone", "accounts")}
 <form id="upload"><div class="cols"><label>Destination<select required name="account_id">${options(accounts.filter((a) => !a.archived))}</select></label><label>Format<select name="format">${formats.map((f) => `<option value="${f}">${f.replace("_", " ")}</option>`).join("")}</select></label></div>
 <label id="drop">${icon("upload")} Drop a statement here or choose a file<input type="file" id="file" required></label>
 <details id="mapping"><summary>CSV column mapping</summary><div class="cols">${["date", "amount", "currency", "fee", "name", "purpose", "reference", "iban"].map((k) => field(k, k, "", "text", "")).join("")}</div></details>
 <button class="btn tone">Preview duplicates</button></form><div id="sample"></div>`;
  const form = $("#upload"),
    file = $("#file"),
    drop = $("#drop");
  let revision = 0;
  function invalidate() {
    revision++;
    $("#sample").innerHTML = "";
  }
  function mapping() {
    const fmt = form.elements.format.value;
    $("#mapping").hidden = fmt === "mt940" || fmt === "camt.053";
    const saved = JSON.parse(
      localStorage.getItem("finance.mapping." + fmt) || "{}",
    );
    all("#mapping input").forEach((i) => (i.value = saved[i.name] || ""));
  }
  mapping();
  form.elements.format.onchange = mapping;
  form.oninput = invalidate;
  drop.ondragover = (e) => {
    e.preventDefault();
    drop.classList.add("drag");
  };
  drop.ondragleave = () => drop.classList.remove("drag");
  drop.ondrop = (e) => {
    e.preventDefault();
    drop.ondragleave();
    file.files = e.dataTransfer.files;
    invalidate();
  };
  form.onsubmit = run(async () => {
    const { format, account_id, ...mapping } = fields(form);
    const rev = revision;
    if (file.files[0].size > 8 * 1024 * 1024)
      throw Error("Choose a statement under 8 MiB.");
    const data = await new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result.split(",")[1]);
      reader.onerror = reject;
      reader.readAsDataURL(file.files[0]);
    });
    const body = { format, account_id, mapping, data };
    const { report, sample } = await api("import/preview", "POST", body);
    if (rev !== revision || !form.isConnected) return;
    localStorage.setItem("finance.mapping." + format, JSON.stringify(mapping));
    $("#sample").innerHTML =
      `<h3>Dry run · ${report.inserted} new · ${report.settled} settled · ${report.duplicates} duplicates</h3>${sample.map((t) => `<div class="row"><small>${esc(t.booking_date)}</small><span>${esc(t.counterparty_name || t.purpose)}</span>${amount(t.amount_cents, t.currency || find(accounts, account_id).currency)}</div>`).join("")}<form id="commit"><button class="btn primary">Commit import</button></form>`;
    $("#commit").onsubmit = run(async () => {
      if (rev !== revision) return;
      const { report } = await api("import/commit", "POST", body);
      view = "tx";
      await load();
      notice(report.inserted + " imported");
    });
  });
}
function challenge(id) {
  const t = find(sessions, id);
  if (!t) return notice("This approval has expired.", true);
  const dlg = $("#tanDialog");
  dlg.innerHTML = `<div class="dlg"><header><span class="ic">${icon("phone")}</span><h2>Confirm pushTAN</h2></header>
 <div class="challenge"><small>${esc(find(connections, t.connection_id)?.name)}</small>${esc(t.challenge_text)}<small>Expires ${stamp(t.expires_at)}</small></div>
 <ol class="flow"><li class="now">Check and approve this request in your pushTAN app.</li><li>Return here to finish syncing.</li></ol><div class="dfoot"><button class="btn" data-close>Cancel</button>${action("resume", "Bestätigt / Fortsetzen", "primary", id)}</div></div>`;
  dlg.showModal();
}
async function sync(id) {
  const targets = connections.filter(
    (c) =>
      (!id || id === c.id) &&
      !c.syncing &&
      ["active", "error"].includes(c.status) &&
      ["fints", "paypal"].includes(c.kind),
  );
  if (!targets.length)
    return sessions.length ? challenge(sessions[0].id) : navigate("conn");
  for (const c of targets) await api("connections/" + c.id + "/sync", "POST");
  await load();
  if (sessions.length) challenge(sessions[0].id);
}
document.addEventListener("click", (e) => {
  if (e.target.closest("button[data-act],button[data-view],button[data-scope]"))
    run(async (e) => {
      const el = e.target.closest("button");
      if (!el) return;
      const { act, id, scope: chosen, view: tab } = el.dataset;
      if (chosen || tab) {
        $("#insp").hidden = true;
        scope = chosen || scope;
        return navigate(tab || view);
      }
      if (!act) return;
      el.disabled = true;
      try {
        switch (act) {
          case "sync":
            await sync();
            break;
          case "one":
            await sync(id);
            break;
          case "tan":
            challenge(id);
            break;
          case "resume":
            await api("tan-sessions/" + id + "/resume", "POST");
            $("#tanDialog").close();
            await load();
            if (sessions.length) challenge(sessions[0].id);
            break;
          case "configure":
            panel = id;
            await navigate("conn");
            break;
          case "more":
            await transactions(true);
            break;
          case "untagged":
            el.ariaPressed = el.ariaPressed === "true" ? "false" : "true";
            await transactions();
            break;
          case "reset":
            for (const sel of ["#q", "#fAcc", "#fRel", "#fCat"])
              $(sel).value = "";
            $("#fUn").ariaPressed = "false";
            await transactions();
            break;
          case "inspect":
            await inspect(id);
            break;
          case "close":
            $("#insp").hidden = true;
            break;
          case "deposit":
            await api("transactions/" + id, "PATCH", {
              business_relevance: "privateinlage",
              business_share_bps: null,
            });
            await transactions();
            await inspect(id);
            break;
          case "confirm":
            await api("recurring/" + id, "PATCH", { confirmed: true });
            await load();
            break;
        }
      } finally {
        el.disabled = false;
      }
    })(e);
});
let timer;
$("#q").oninput = () => {
  clearTimeout(timer);
  timer = setTimeout(
    run(() => transactions()),
    180,
  );
};
for (const sel of ["#fAcc", "#fCat", "#fRel"])
  $(sel).onchange = run(() => transactions());
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") $("#insp").hidden = true;
  if (e.key === "/" && view === "tx" && !e.target.matches("input,select")) {
    e.preventDefault();
    $("#q").focus();
  }
});
run(async () => {
  await load();
  const tx = params.get("tx");
  if (tx && /^[a-f0-9-]{36}$/.test(tx)) await inspect(tx);
  if (params.has("tan")) challenge(params.get("tan"));
})();
