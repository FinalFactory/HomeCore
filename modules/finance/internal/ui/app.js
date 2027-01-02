import { $, api, esc, fields, notice, run, settings, stamp } from "./skin.js";
const all = (selector) => [...document.querySelectorAll(selector)];
const params = new URLSearchParams(location.search);

const RANGES = [
  ["this_month", "This month"],
  ["last_month", "Last month"],
  ["3m", "3M"],
  ["6m", "6M"],
  ["12m", "12M"],
  ["ytd", "YTD"],
  ["last_year", "Last year"],
  ["all", "All time"],
];
const ACCOUNT_TYPES = [
  ["checking", "Checking / Girokonto"],
  ["savings", "Savings / Tagesgeld"],
  ["credit_card", "Credit Card"],
  ["paypal", "PayPal"],
  ["platform_balance", "Platform Balance"],
  ["cash", "Cash / Kasse"],
];
const RELEVANCE_OPTIONS = [
  ["none", "Private (0% business)"],
  ["auto_business", "Business (100%)"],
  ["split", "Split (custom %)"],
  ["privateinlage", "Privateinlage"],
  ["privatentnahme", "Privatentnahme"],
];
const DUP_CHECK_LEVELS = [
  [
    "strict",
    "High (Strict)",
    "Flag same amount from this merchant within 7 days, even if text differs.",
  ],
  [
    "normal",
    "Normal (Default)",
    "Flag same amount from this merchant within 3 days.",
  ],
  [
    "relaxed",
    "Low (Same text required)",
    "Only flag within 3 days when purpose text is identical and reference IDs don't differ. Recommended for Amazon & multi-item stores.",
  ],
  [
    "off",
    "Off (Disabled)",
    "Never flag duplicate-charge alerts for this merchant.",
  ],
];
const dupLevelShort = (lvl) =>
  lvl === "strict"
    ? "Dup: High"
    : lvl === "relaxed"
      ? "Dup: Low (same text)"
      : lvl === "off"
        ? "Dup: Off"
        : "";
const llmStatusLabel = (t) =>
  t.llm_status === "manual_override"
    ? "Manual override"
    : t.llm_status === "tagged"
      ? `AI · ${Math.round((t.llm_confidence || 0) * 100)}%`
      : t.llm_status === "skipped"
        ? "Rule / skipped"
        : "AI: untagged";
const llmStatusTone = (t) =>
  t.llm_status === "manual_override"
    ? "in"
    : t.llm_status === "tagged"
      ? "ai"
      : "";
const CAT_COLORS = [
  "#55d39a",
  "#7ec8ff",
  "#ffb38a",
  "#c7a6ff",
  "#f5c469",
  "#ff8fb1",
  "#63e0d8",
  "#94a3b8",
];

let scope = "all",
  view = settings
    ? params.get("panel") === "ai" || params.get("panel") === "categories"
      ? "rules"
      : "conn"
    : params.has("tx")
      ? "tx"
      : "overview",
  panel = params.get("panel") || "accounts",
  analyticsTab = "categories",
  analyticsRange = "6m",
  analyticsFrom = "",
  analyticsTo = "",
  analyticsAccount = "",
  analyticsCurrency = "",
  cpGroupBy = "iban",
  cpSort = "expense",
  cpSearch = "";

let accounts = [],
  connections = [],
  categories = [],
  rules = [],
  sessions = [],
  recurring = [],
  aiSettings = null,
  aiStatus = null,
  aiProviders = [],
  analyticsData = null,
  rows = [],
  txSummary = null,
  next = null,
  sequence = 0,
  aiPollTimer = 0;

const selectedTx = new Set();
let extraFilter = { iban: "", merchant: "", tag: "" };

const icon = (n) =>
  `<svg class="i" aria-hidden="true"><use href="#i-${n}"/></svg>`;
const money = (n, c = "EUR") =>
  new Intl.NumberFormat("de-DE", { style: "currency", currency: c || "EUR" }).format(
    (Number(n) || 0) / 100,
  );
const amount = (n, c = "EUR") =>
  `<span class="am ${n > 0 ? "pos" : n < 0 ? "neg" : ""}">${money(n, c)}</span>`;
const badge = (s, c = "") => `<span class="bd ${c}">${esc(s)}</span>`;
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
    [
      { id: "private", name: "Private" },
      { id: "business", name: "Business" },
      { id: "mixed", name: "Mixed" },
    ],
    v || "private",
  );
const find = (items, id) => items.find((x) => x.id === id);
const field = (label, key, value = "", type = "text", extra = "required") =>
  `<label class="field"><span>${label}</span><input type="${type}" name="${key}" value="${esc(value ?? "")}" ${extra} autocomplete="off"></label>`;
const action = (name, label, cls = "", id = "") =>
  `<button type="button" class="btn ${cls}" data-act="${name}" data-id="${esc(id)}">${label}</button>`;
const fmtIban = (s) =>
  String(s || "")
    .replace(/\s+/g, "")
    .replace(/(.{4})/g, "$1 ")
    .trim();
const catColor = (c, idx = 0) =>
  c?.color && /^#[0-9a-f]{6}$/i.test(c.color)
    ? c.color
    : CAT_COLORS[idx % CAT_COLORS.length];

function deltaBadge(curr, prev, invert = false) {
  if (!prev) return "";
  const diff = curr - prev;
  const pct = Math.round((diff / Math.abs(prev)) * 100);
  if (!Number.isFinite(pct) || pct === 0) return "";
  const good = invert ? diff < 0 : diff > 0;
  return `<span class="bd ${good ? "ok" : "dg"}">${pct > 0 ? "+" : ""}${pct}% vs prev</span>`;
}

function openModal(title, bodyHtml, wide = false) {
  const dlg = $("#modalDialog");
  dlg.classList.toggle("wide", Boolean(wide));
  dlg.innerHTML = `<div class="dlg"><header><h2 class="grow">${title}</h2><button type="button" class="btn icon" data-close aria-label="Close">${icon("x")}</button></header>${bodyHtml}</div>`;
  dlg.showModal();
}

function closeModal() {
  const dlg = $("#modalDialog");
  if (dlg?.open) dlg.close();
}

async function copyText(text, label = "Copied") {
  if (!navigator.clipboard) throw Error("Clipboard unavailable");
  await navigator.clipboard.writeText(text);
  notice(label + " copied");
}

function scheduleAIPoll(ms = 1200) {
  if (aiPollTimer) clearTimeout(aiPollTimer);
  aiPollTimer = setTimeout(async () => {
    aiPollTimer = 0;
    if (document.hidden) return;
    try {
      aiStatus = await api("ai/status");
      if (view === "rules") renderRulesAndAI();
      if (aiStatus?.running) {
        scheduleAIPoll(1200);
      } else {
        await load();
        if (aiStatus?.last_error) {
          notice("AI tagging finished with errors: " + aiStatus.last_error, true);
        } else {
          notice(`AI tagging complete (${aiStatus?.tagged || 0} tagged)`);
        }
      }
    } catch {
      /* ignore transient poll error */
    }
  }, ms);
}

async function fetchAnalytics() {
  const q = new URLSearchParams({
    scope,
    range: analyticsRange,
    group_by: cpGroupBy,
  });
  if (analyticsFrom) q.set("from", analyticsFrom);
  if (analyticsTo) q.set("to", analyticsTo);
  if (analyticsAccount) q.set("account_id", analyticsAccount);
  if (analyticsCurrency) q.set("currency", analyticsCurrency);
  analyticsData = await api("analytics?" + q);
  return analyticsData;
}

async function load() {
  const [accts, conns, cats, rls, sess, rec, st] = await Promise.all([
    api("accounts"),
    api("connections"),
    api("categories"),
    api("rules"),
    api("tan-sessions"),
    api("recurring"),
    api("ai/status").catch(() => null),
  ]);
  accounts = accts || [];
  connections = conns || [];
  categories = (cats || []).sort((a, b) => a.name.localeCompare(b.name));
  rules = rls || [];
  sessions = sess || [];
  recurring = rec || [];
  aiStatus = st;
  if (aiStatus?.running && !aiPollTimer) scheduleAIPoll(1200);

  for (const [id, title, items] of [
    ["#fAcc", "All accounts", accounts],
    ["#fCat", "All categories", categories],
  ]) {
    const sel = $(id);
    if (sel) {
      sel.innerHTML =
        `<option value="">${title}</option>` + options(items, sel.value);
    }
  }
  if ($("#unN") && aiStatus) {
    $("#unN").textContent = aiStatus.untagged ? String(aiStatus.untagged) : "";
  }
  await navigate(view);
}

async function navigate(tab) {
  view = tab;
  all(".view").forEach((el) => (el.hidden = el.id !== "v-" + view));
  all("[data-view]").forEach((el) =>
    el.setAttribute("aria-selected", String(el.dataset.view === view)),
  );
  all("[data-scope]").forEach((el) =>
    el.setAttribute("aria-pressed", String(el.dataset.scope === scope)),
  );
  $(".scope").hidden = view === "conn" || view === "rules";
  $("#connDot").hidden = !connections.some((c) => c.status !== "active");
  $("#syncBtn").innerHTML = icon("sync") + "<span>Sync now</span>";

  if (view === "tx") return transactions();
  if (view === "conn") return connectionsView();
  if (view === "rules") {
    const [settingsRes, statusRes, provRes] = await Promise.all([
      api("settings/ai"),
      api("ai/status"),
      api("ai/providers").catch(() => ({ providers: [] })),
    ]);
    aiSettings = settingsRes;
    aiStatus = statusRes;
    aiProviders = provRes.providers || [];
    return renderRulesAndAI();
  }
  await fetchAnalytics();
  if (view === "analytics") return renderAnalytics();
  return dashboard();
}

function drillToTransactions(opts = {}) {
  extraFilter = {
    iban: opts.iban || "",
    merchant: opts.merchant || "",
    tag: opts.tag || "",
  };
  $("#q").value = opts.q || "";
  $("#fAcc").value = opts.account_id || "";
  $("#fCat").value = opts.category_id || "";
  $("#fDir").value = opts.direction || "";
  $("#fRel").value = opts.business_relevance || "";
  $("#fFrom").value = opts.from || "";
  $("#fTo").value = opts.to || "";
  $("#fUn").ariaPressed = opts.untagged ? "true" : "false";
  selectedTx.clear();
  return navigate("tx");
}

function rangeBarHTML(compact = false) {
  const curSel =
    analyticsData?.currencies?.length > 1
      ? `<select class="miniSel" id="anCurr" aria-label="Currency">${analyticsData.currencies
          .map(
            (c) =>
              `<option value="${esc(c)}" ${c === analyticsData.period.currency ? "selected" : ""}>${esc(c)}</option>`,
          )
          .join("")}</select>`
      : "";
  const acctSel = !compact
    ? `<select class="miniSel" id="anAcc" aria-label="Account"><option value="">All accounts</option>${options(accounts, analyticsAccount)}</select>`
    : "";
  const dates = !compact
    ? `<div class="datePair"><input type="date" id="anFrom" class="dateInp" value="${esc(analyticsFrom || analyticsData?.period?.from || "")}" aria-label="From date"><span>–</span><input type="date" id="anTo" class="dateInp" value="${esc(analyticsTo || analyticsData?.period?.to || "")}" aria-label="To date"></div>`
    : "";
  return `<div class="rangePills" role="group" aria-label="Date range">${RANGES.map(
    ([k, lbl]) =>
      `<button type="button" class="rpill" data-range="${k}" aria-pressed="${!analyticsFrom && !analyticsTo && analyticsRange === k}">${lbl}</button>`,
  ).join("")}</div><span class="grow"></span>${acctSel}${curSel}${dates}`;
}

function bindRangeControls(root) {
  root.querySelectorAll("[data-range]").forEach((b) => {
    b.onclick = run(async () => {
      analyticsRange = b.dataset.range;
      analyticsFrom = "";
      analyticsTo = "";
      await fetchAnalytics();
      if (view === "analytics") renderAnalytics();
      else dashboard();
    });
  });
  const acc = $("#anAcc");
  if (acc)
    acc.onchange = run(async () => {
      analyticsAccount = acc.value;
      await fetchAnalytics();
      renderAnalytics();
    });
  const curr = $("#anCurr");
  if (curr)
    curr.onchange = run(async () => {
      analyticsCurrency = curr.value;
      await fetchAnalytics();
      if (view === "analytics") renderAnalytics();
      else dashboard();
    });
  const from = $("#anFrom"),
    to = $("#anTo");
  if (from && to) {
    const onDate = run(async () => {
      analyticsFrom = from.value;
      analyticsTo = to.value;
      await fetchAnalytics();
      renderAnalytics();
    });
    from.onchange = onDate;
    to.onchange = onDate;
  }
}

function miniSparkSVG(values, color = "var(--accent)") {
  const max = Math.max(1, ...values);
  const pts = values
    .map((v, i) => `${i * 16},${22 - Math.round((v / max) * 18)}`)
    .join(" ");
  return `<svg class="mspark" viewBox="0 0 80 24" preserveAspectRatio="none" aria-hidden="true"><polyline fill="none" stroke="${color}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" points="${pts}"/></svg>`;
}

// ============================================================================
// OVERVIEW
// ============================================================================
function dashboard() {
  const data = analyticsData;
  if (!data) return;
  const k = data.kpis;
  const cur = data.period.currency;
  const accts = accounts.filter(
    (a) => !a.archived && (scope === "all" || scope === a.scope),
  );
  const activeIssues = connections.filter((c) => c.status !== "active");
  const banners = [];
  for (const c of activeIssues) {
    const tan = sessions.find((x) => x.connection_id === c.id);
    banners.push(
      `<div class="banner ${tan ? "wn" : "dg"}"><div class="ic">${icon(tan ? "phone" : "lock")}</div><div class="grow"><h2>${esc(c.name)} · ${tan ? "pushTAN required" : c.status === "auth_locked" ? "PIN lockout protection" : "Check connection"}</h2><p>${tan ? "Approve the request in your pushTAN app." : esc(c.last_error)}</p></div>${tan ? action("tan", "Confirm pushTAN", "primary", tan.id) : action("configure", "Review credentials", "danger", c.id)}</div>`,
    );
  }
  if (!accounts.length) {
    banners.push(
      `<div class="banner ok"><div class="ic">${icon("bank")}</div><div class="grow"><h2>Connect your first account</h2><p>Sync FinTS 3.0 or PayPal, or import a CSV / CAMT.053 / MT940 statement.</p></div>${action("configure", "Add connection", "primary", "fints")}</div>`,
    );
  } else if (aiStatus?.untagged > 0) {
    banners.push(
      `<div class="banner aiBan"><div class="ic">${icon("spark")}</div><div class="grow"><h2>${aiStatus.untagged} untagged transactions</h2><p>${aiStatus.configured ? `Ready to auto-categorize with ${esc(aiStatus.provider)} (${esc(aiStatus.model)}).` : "Configure your local Ollama or OpenAI endpoint in Rules & AI to auto-tag transactions."}</p></div>${aiStatus.configured ? action("ai-run-now", aiStatus.running ? `Tagging ${aiStatus.processed}/${aiStatus.total}…` : "Run AI auto-tagger", "primary") : action("go-rules", "Configure AI", "tone")}</div>`,
    );
  }
  $("#banner").innerHTML = banners.join("");

  $("#ovRangeBar").innerHTML = rangeBarHTML(true);
  bindRangeControls($("#ovRangeBar"));

  $("#ovKpis").innerHTML = [
    [
      "Net worth",
      money(k.net_worth_cents, cur),
      `${accts.length} active account${accts.length === 1 ? "" : "s"}`,
      "",
    ],
    [
      "Income",
      money(k.income_cents, cur),
      `Avg ${money(k.avg_monthly_income_cents, cur)}/mo`,
      deltaBadge(k.income_cents, k.prev_income_cents, false),
    ],
    [
      "Expenses",
      money(k.expense_cents, cur),
      `Avg ${money(k.avg_monthly_expense_cents, cur)}/mo`,
      deltaBadge(-k.expense_cents, -k.prev_expense_cents, true),
    ],
    [
      "Net cashflow",
      money(k.net_cents, cur),
      `Savings rate ${k.savings_rate_pct}%`,
      deltaBadge(k.net_cents, k.prev_net_cents, false),
    ],
    [
      "Fixed recurring",
      money(k.fixed_monthly_cents, cur) + "/mo",
      `${money(k.fixed_monthly_cents * 12, cur)}/yr projected`,
      "",
    ],
  ]
    .map(
      ([lbl, val, sub, extra]) =>
        `<div class="kpiCard"><div class="row"><span class="label grow">${lbl}</span>${extra}</div><div class="kpiVal">${val}</div><small>${sub}</small></div>`,
    )
    .join("");

  // Net worth sparkline + interactive editable account list
  const monthly = data.monthly || [];
  const hist = monthly.length
    ? monthly.map((m) => m.balance_cents)
    : [k.net_worth_cents, k.net_worth_cents];
  const low = Math.min(...hist),
    span = Math.max(1, Math.max(...hist) - low);
  const stepX = hist.length > 1 ? 200 / (hist.length - 1) : 200;
  const line = hist
    .map((v, i) => `${(i * stepX).toFixed(1)},${(54 - (48 * (v - low)) / span).toFixed(1)}`)
    .join(" ");

  $("#nw").innerHTML = `
    <div class="l">
      <div class="row"><span class="label grow">Accounts · ${esc(scope)}</span>${action("configure", icon("sliders") + " Manage", "sm ghost", "accounts")}</div>
      <div class="fig">${money(k.net_worth_cents, cur)}</div>
      <svg class="spark" viewBox="0 0 200 60" preserveAspectRatio="none" role="img" aria-label="Balance trajectory"><polygon class="ar" points="0,60 ${line} 200,60"/><polyline class="ln" points="${line}"/></svg>
      <div class="axis"><span>${monthly[0]?.month || data.period.from.slice(0, 7)}</span><span>${esc(cur)} · ${k.tx_count} tx</span><span>${monthly.at(-1)?.month || "Now"}</span></div>
    </div>
    <div class="accts">${
      accts
        .map(
          (a) => `<div class="acct ${a.scope === "business" ? "b" : ""}">
            <button type="button" class="acctMain" data-act="filter-acct" data-id="${esc(a.id)}" title="View transactions for ${esc(a.name)}">
              <i class="dot" style="--c:${esc(a.color || (a.scope === "business" ? "var(--scope-business)" : "var(--scope-private)"))}"></i>
              <div class="grow"><b>${esc(a.name)}</b><small>${badge(a.scope, a.scope === "business" ? "b" : a.scope === "mixed" ? "xf" : "p")} ${esc(a.iban ? "···" + a.iban.slice(-4) : a.account_type)}</small></div>
              ${amount(a.current_balance_cents, a.currency)}
            </button>
            <button type="button" class="btn icon sm" data-act="edit-account" data-id="${esc(a.id)}" title="Edit account (name, business/private scope, type)" aria-label="Edit ${esc(a.name)}">${icon("edit")}</button>
          </div>`,
        )
        .join("") || empty("No accounts in this scope")
    }</div>`;

  // Cashflow bar chart
  const recentMonths = monthly.slice(-12);
  const maxBar = Math.max(
    1,
    ...recentMonths.flatMap((m) => [m.income_cents, -m.expense_cents]),
  );
  const latest = recentMonths.at(-1) || {
    month: data.period.to.slice(0, 7),
    income_cents: 0,
    expense_cents: 0,
    net_cents: 0,
  };
  $("#cf").innerHTML = `
    <div class="l">
      <span class="label">Cashflow · ${esc(latest.month)}</span>
      <div class="fig ${latest.net_cents > 0 ? "pos" : ""}">${money(latest.net_cents, cur)}</div>
      <div class="io">
        <div><span><i></i>In</span>${amount(latest.income_cents, cur)}</div>
        <div class="o"><span><i></i>Out</span>${amount(latest.expense_cents, cur)}</div>
      </div>
      <small>Transfers excluded (${money(k.transfer_volume_cents, cur)})</small>
    </div>
    <div>
      <div class="bars">${
        recentMonths
          .map(
            (m, i) =>
              `<div class="mcol ${i === recentMonths.length - 1 ? "on" : ""}" title="${m.month}: In ${money(m.income_cents, cur)} · Out ${money(m.expense_cents, cur)} · Net ${money(m.net_cents, cur)}"><span class="bw"><i class="bi" style="height:${(100 * m.income_cents) / maxBar}%"></i><i class="bo" style="height:${(-100 * m.expense_cents) / maxBar}%"></i></span>${m.month.slice(-2)}</div>`,
          )
          .join("") || empty("No monthly data")
      }</div>
      <div class="row"><small class="grow">${esc(cur)} · ${recentMonths.length} months</small>${action("go-analytics", "Full trends →", "sm ghost", "cashflow")}</div>
    </div>`;

  // Top Spending Categories (clickable to filter transactions!)
  const expCats = (data.categories || []).filter((c) => c.expense_cents > 0);
  $("#cats").innerHTML =
    `<header><h2>Spending by category</h2><span class="grow"></span>${action("go-analytics", "All categories →", "sm ghost", "categories")}</header>` +
    (expCats
      .slice(0, 8)
      .map((c, idx) => {
        const col = catColor(c, idx);
        const over =
          c.monthly_budget_cents &&
          c.current_month_spent_cents > c.monthly_budget_cents;
        return `<button type="button" class="catrow clickrow" data-act="drill-cat" data-id="${esc(c.id)}">
          <div class="n"><i class="dot" style="--c:${col}"></i><span>${esc(c.name)}</span>${over ? '<small class="over">Over budget</small>' : ""}</div>
          <div class="track"><span class="f" style="background:${col};width:${Math.max(2, c.share_pct)}%"></span></div>
          <span class="v">${money(c.expense_cents, cur)}</span>
          <span class="pc">${c.share_pct}%</span>
        </button>`;
      })
      .join("") || empty("No booked expenses in this range"));

  // Top Counterparties / IBANs preview
  const topCps = (data.counterparties || []).slice(0, 7);
  $("#topPayees").innerHTML =
    `<header><h2>Top counterparties &amp; IBANs</h2><span class="grow"></span>${action("go-analytics", "IBAN Explorer →", "sm ghost", "counterparties")}</header>` +
    (topCps
      .map(
        (cp) => `<div class="cprow">
          <button type="button" class="cprowMain clickrow" data-act="merchant-profile" data-iban="${esc(cp.iban)}" data-merchant="${esc(cp.name)}" title="Open merchant profile & duplicate check settings">
            <div class="grow"><b>${esc(cp.name)}${dupLevelShort(cp.duplicate_check_level) ? " " + badge(dupLevelShort(cp.duplicate_check_level), "in") : ""}</b><small class="mono">${cp.iban ? esc(fmtIban(cp.iban)) : esc(cp.top_category_name || "No IBAN")} · ${cp.tx_count} tx</small></div>
            <div class="cpNums">
              ${cp.expense_cents ? `<span class="am neg">−${money(cp.expense_cents, cur)}</span>` : ""}
              ${cp.income_cents ? `<span class="am pos">+${money(cp.income_cents, cur)}</span>` : ""}
            </div>
          </button>
          <button type="button" class="btn sm ghost" data-act="drill-cp" data-iban="${esc(cp.iban)}" data-merchant="${esc(cp.name)}" title="Filter transactions">Tx</button>
        </div>`,
      )
      .join("") || empty("No counterparties in this range"));

  // Upcoming recurring bills
  $("#rec").innerHTML =
    `<header><h2>Upcoming recurring bills</h2><span class="grow"></span>${action("go-analytics", "Manage →", "sm ghost", "subscriptions")}</header>` +
    (recurring
      .filter((r) => accts.some((a) => a.id === r.account_id))
      .sort((a, b) => a.next_due.localeCompare(b.next_due))
      .slice(0, 6)
      .map(
        (r) =>
          `<div class="due"><div class="dt"><b>${r.next_due.slice(8)}</b><small>${r.next_due.slice(5, 7)}</small></div><div><div class="n">${esc(r.name)}</div><span class="m">${r.frequency} ${r.price_change ? badge("Price changed", "wn") : ""}${r.confirmed ? "" : action("confirm", "Confirm", "sm", r.id)}</span></div>${amount(r.expected_amount_cents, r.currency)}</div>`,
      )
      .join("") || empty("No upcoming bills detected yet"));

  // Smart Insights preview
  const ins = data.insights || [];
  $("#ovInsights").innerHTML =
    `<header><h2>Insights &amp; alerts</h2><span class="grow"></span>${action("go-analytics", "All insights →", "sm ghost", "insights")}</header>` +
    (ins
      .slice(0, 5)
      .map(
        (item) => `<div class="insRow ${item.severity === "warning" ? "wn" : ""}">
          ${icon(item.severity === "warning" ? "alert" : "info")}
          <div class="grow"><b>${esc(item.title)}</b><small>${esc(item.detail)}</small></div>
          ${item.amount_cents ? amount(item.amount_cents, cur) : ""}
          ${item.kind === "duplicate" && item.merchant ? `<button type="button" class="btn sm ghost" data-act="merchant-profile" data-merchant="${esc(item.merchant)}" title="Adjust duplicate detection sensitivity for ${esc(item.merchant)}">${icon("sliders")} Check</button>` : ""}
          ${item.tx_id ? action("open-tx", "View", "sm ghost", item.tx_id) : ""}
        </div>`,
      )
      .join("") || empty("No anomalies or budget alerts in this period."));
}

// ============================================================================
// DEEP ANALYTICS (Categories, IBAN/Counterparty Explorer, Cashflow, Tags, Insights)
// ============================================================================
function renderAnalytics() {
  const data = analyticsData;
  if (!data) return;
  const cur = data.period.currency;
  const k = data.kpis;
  const root = $("#analyticsRoot");

  const subTabs = [
    ["categories", "Categories & Budgets", "pie"],
    ["counterparties", "Payees & IBANs", "users"],
    ["cashflow", "Cashflow & Trends", "chart"],
    ["subscriptions", "Tags & Subscriptions", "repeat"],
    ["insights", `Insights (${(data.insights || []).length})`, "alert"],
  ];

  let bodyHtml = "";
  if (analyticsTab === "categories") {
    const cats = data.categories || [];
    const expCats = cats.filter((c) => c.expense_cents > 0);
    const totalExp = expCats.reduce((s, c) => s + c.expense_cents, 0);
    // Build SVG Donut
    let accPct = 0;
    const radius = 56,
      circ = 2 * Math.PI * radius;
    const slices = expCats
      .slice(0, 8)
      .map((c, i) => {
        const pct = totalExp ? c.expense_cents / totalExp : 0;
        const dash = `${(pct * circ).toFixed(2)} ${circ.toFixed(2)}`;
        const offset = (-accPct * circ).toFixed(2);
        accPct += pct;
        return `<circle r="${radius}" cx="72" cy="72" fill="none" stroke="${catColor(c, i)}" stroke-width="18" stroke-dasharray="${dash}" stroke-dashoffset="${offset}"/>`;
      })
      .join("");

    bodyHtml = `
      <div class="anGrid">
        <article class="card s4 donutCard">
          <header><h2>Expense distribution</h2><span class="grow"></span><small>${esc(data.period.from)} → ${esc(data.period.to)}</small></header>
          <div class="donutWrap">
            <svg viewBox="0 0 144 144" class="donut" role="img" aria-label="Expense donut chart">
              <circle r="${radius}" cx="72" cy="72" fill="none" stroke="var(--surface-raised)" stroke-width="18"/>
              ${slices}
            </svg>
            <div class="donutCenter"><small>Total spent</small><b>${money(totalExp, cur)}</b></div>
          </div>
          <div class="legendList">${expCats
            .slice(0, 8)
            .map(
              (c, i) =>
                `<div class="legItem"><i class="dot" style="--c:${catColor(c, i)}"></i><span class="grow">${esc(c.name)}</span><b>${c.share_pct}%</b></div>`,
            )
            .join("")}</div>
        </article>
        <article class="card s8">
          <header>
            <h2>All categories &amp; monthly budgets</h2>
            <span class="grow"></span>
            ${action("edit-category", icon("plus") + " New category", "sm primary")}
          </header>
          <div class="anTableWrap">
            <table class="anTable">
              <thead><tr><th>Category</th><th>Scope</th><th class="r">Tx</th><th class="r">Spent</th><th class="r">Income</th><th class="r">Avg/mo</th><th>Budget (this mo)</th><th>6M Trend</th><th></th></tr></thead>
              <tbody>${
                cats
                  .map((c, idx) => {
                    const col = catColor(c, idx);
                    const bud = c.monthly_budget_cents || 0;
                    const budPct = bud
                      ? Math.min(100, Math.round((c.current_month_spent_cents * 100) / bud))
                      : 0;
                    const over = bud > 0 && c.current_month_spent_cents > bud;
                    return `<tr>
                      <td><div class="row"><i class="dot" style="--c:${col}"></i><b>${esc(c.name)}</b></div></td>
                      <td>${badge(c.scope, c.scope === "business" ? "b" : c.scope === "private" ? "p" : "")}</td>
                      <td class="r">${c.tx_count}</td>
                      <td class="r">${c.expense_cents ? `<span class="am neg">−${money(c.expense_cents, cur)}</span>` : "—"}</td>
                      <td class="r">${c.income_cents ? `<span class="am pos">+${money(c.income_cents, cur)}</span>` : "—"}</td>
                      <td class="r">${c.avg_monthly_cents ? money(c.avg_monthly_cents, cur) : "—"}</td>
                      <td>${
                        bud
                          ? `<div class="budCell"><div class="track sm"><span class="f" style="background:${over ? "var(--danger)" : col};width:${budPct}%"></span></div><small class="${over ? "danger" : ""}">${money(c.current_month_spent_cents, cur)} / ${money(bud, cur)}</small></div>`
                          : `<small class="muted">No budget</small>`
                      }</td>
                      <td>${miniSparkSVG(c.trend || [0, 0, 0, 0, 0, 0], col)}</td>
                      <td class="r nowrap">
                        <button type="button" class="btn sm ghost" data-act="drill-cat" data-id="${esc(c.id)}">Tx</button>
                        ${c.id ? `<button type="button" class="btn icon sm" data-act="edit-category" data-id="${esc(c.id)}" title="Edit category & budget">${icon("edit")}</button>` : ""}
                      </td>
                    </tr>`;
                  })
                  .join("") ||
                `<tr><td colspan="9">${empty("No categorized transactions in this period")}</td></tr>`
              }</tbody>
            </table>
          </div>
        </article>
      </div>`;
  } else if (analyticsTab === "counterparties") {
    const q = cpSearch.trim().toLowerCase();
    const list = (data.counterparties || [])
      .filter(
        (cp) =>
          !q ||
          cp.name.toLowerCase().includes(q) ||
          cp.iban.toLowerCase().includes(q) ||
          cp.top_category_name.toLowerCase().includes(q),
      )
      .sort((a, b) => {
        if (cpSort === "income") return b.income_cents - a.income_cents;
        if (cpSort === "net") return b.net_cents - a.net_cents;
        if (cpSort === "count") return b.tx_count - a.tx_count;
        return b.expense_cents - a.expense_cents;
      });
    const sumExp = list.reduce((s, x) => s + x.expense_cents, 0);
    const sumInc = list.reduce((s, x) => s + x.income_cents, 0);

    bodyHtml = `
      <article class="card">
        <header class="wrapHead">
          <div>
            <h2>Counterparty &amp; IBAN Explorer</h2>
            <small>See exactly how much money each IBAN or merchant has cost you or sent you.</small>
          </div>
          <span class="grow"></span>
          <div class="seg sm" role="group" aria-label="Group by">
            <button type="button" data-cpgroup="iban" aria-pressed="${cpGroupBy === "iban"}">By IBAN</button>
            <button type="button" data-cpgroup="merchant" aria-pressed="${cpGroupBy === "merchant"}">By Merchant</button>
          </div>
          <select id="cpSortSel" class="miniSel" aria-label="Sort counterparties">
            <option value="expense" ${cpSort === "expense" ? "selected" : ""}>Most spent</option>
            <option value="income" ${cpSort === "income" ? "selected" : ""}>Most received</option>
            <option value="net" ${cpSort === "net" ? "selected" : ""}>Highest net</option>
            <option value="count" ${cpSort === "count" ? "selected" : ""}>Most transactions</option>
          </select>
        </header>
        <div class="cpToolbar">
          <div class="search grow">
            ${icon("search")}
            <input id="cpSearchInp" type="search" value="${esc(cpSearch)}" placeholder="Filter by IBAN (e.g. DE89...), merchant name, or category…" autocomplete="off" />
          </div>
          <div class="cpTotals">
            <span>Showing <b>${list.length}</b></span>
            <span>Cost: <b class="neg">−${money(sumExp, cur)}</b></span>
            <span>Received: <b class="pos">+${money(sumInc, cur)}</b></span>
            <span>Net: <b>${money(sumInc - sumExp, cur)}</b></span>
          </div>
        </div>
        <div class="anTableWrap">
          <table class="anTable">
            <thead><tr><th>Counterparty &amp; IBAN</th><th>Primary Category</th><th class="r">Tx</th><th class="r">Total Cost (Out)</th><th class="r">Received (In)</th><th class="r">Net</th><th class="r">Avg/Tx</th><th>Active</th><th></th></tr></thead>
            <tbody>${
              list
                .map(
                  (cp) => `<tr>
                    <td>
                      <div class="row smGap wrap">
                        <button type="button" class="linkBtn" data-act="merchant-profile" data-iban="${esc(cp.iban)}" data-merchant="${esc(cp.name)}">${esc(cp.name)}</button>
                        ${dupLevelShort(cp.duplicate_check_level) ? badge(dupLevelShort(cp.duplicate_check_level), "in") : ""}
                      </div>
                      <div class="row smGap">${
                        cp.iban
                          ? `<code class="mono muted">${esc(fmtIban(cp.iban))}</code><button type="button" class="btn icon xs" data-act="copy-iban" data-id="${esc(cp.iban)}" title="Copy IBAN">${icon("copy")}</button>`
                          : `<small class="muted">No IBAN</small>`
                      }</div>
                    </td>
                    <td>${cp.top_category_name ? badge(cp.top_category_name) : `<small class="muted">Untagged</small>`}</td>
                    <td class="r">${cp.tx_count}</td>
                    <td class="r">${cp.expense_cents ? `<span class="am neg">−${money(cp.expense_cents, cur)}</span>` : "—"}</td>
                    <td class="r">${cp.income_cents ? `<span class="am pos">+${money(cp.income_cents, cur)}</span>` : "—"}</td>
                    <td class="r">${amount(cp.net_cents, cur)}</td>
                    <td class="r"><small>${money(cp.avg_cents, cur)}</small></td>
                    <td class="nowrap"><small>${esc(cp.first_date)}<br>→ ${esc(cp.last_date)}</small></td>
                    <td class="r nowrap">
                      <button type="button" class="btn sm ghost" data-act="merchant-profile" data-iban="${esc(cp.iban)}" data-merchant="${esc(cp.name)}" title="Open merchant profile & duplicate detection settings">${icon("sliders")} Profile</button>
                      <button type="button" class="btn sm ghost" data-act="drill-cp" data-iban="${esc(cp.iban)}" data-merchant="${esc(cp.name)}">Tx</button>
                      <button type="button" class="btn sm ghost" data-act="rule-from-cp" data-iban="${esc(cp.iban)}" data-merchant="${esc(cp.name)}" title="Create auto-tagging rule">${icon("pin")} Rule</button>
                    </td>
                  </tr>`,
                )
                .join("") ||
              `<tr><td colspan="9">${empty("No matching counterparties or IBANs")}</td></tr>`
            }</tbody>
          </table>
        </div>
      </article>`;
  } else if (analyticsTab === "cashflow") {
    const monthly = data.monthly || [];
    const maxV = Math.max(
      1,
      ...monthly.flatMap((m) => [m.income_cents, -m.expense_cents]),
    );
    bodyHtml = `
      <article class="card">
        <header><h2>Monthly Cashflow &amp; Savings Rate</h2><span class="grow"></span><small>${monthly.length} months · ${esc(cur)}</small></header>
        <div class="bigBars">${
          monthly
            .map(
              (m) => `<div class="bmCol" title="${m.month}: In ${money(m.income_cents, cur)} · Out ${money(m.expense_cents, cur)} · Net ${money(m.net_cents, cur)} (${m.savings_rate_pct}%)">
                <div class="bw">
                  <i class="bi" style="height:${(100 * m.income_cents) / maxV}%"></i>
                  <i class="bo" style="height:${(-100 * m.expense_cents) / maxV}%"></i>
                </div>
                <span class="bmLbl">${esc(m.month)}</span>
                <small class="${m.net_cents >= 0 ? "pos" : "neg"}">${m.savings_rate_pct}%</small>
              </div>`,
            )
            .join("") || empty("No monthly cashflow in this period")
        }</div>
        <div class="anTableWrap" style="margin-top:16px">
          <table class="anTable">
            <thead><tr><th>Month</th><th class="r">Tx</th><th class="r">Income</th><th class="r">Expenses</th><th class="r">Net Cashflow</th><th class="r">Savings Rate</th><th class="r">Est. End Balance</th></tr></thead>
            <tbody>${[...monthly]
              .reverse()
              .map(
                (m) => `<tr>
                  <td><b>${esc(m.month)}</b></td>
                  <td class="r">${m.tx_count}</td>
                  <td class="r"><span class="am pos">+${money(m.income_cents, cur)}</span></td>
                  <td class="r"><span class="am neg">${money(m.expense_cents, cur)}</span></td>
                  <td class="r">${amount(m.net_cents, cur)}</td>
                  <td class="r">${badge(m.savings_rate_pct + "%", m.savings_rate_pct >= 20 ? "ok" : m.savings_rate_pct < 0 ? "dg" : "")}</td>
                  <td class="r">${money(m.balance_cents, cur)}</td>
                </tr>`,
              )
              .join("")}</tbody>
          </table>
        </div>
      </article>
      <article class="card">
        <header><h2>Per-Account Performance</h2><span class="grow"></span><small>${esc(data.period.from)} → ${esc(data.period.to)}</small></header>
        <div class="anTableWrap">
          <table class="anTable">
            <thead><tr><th>Account</th><th>Scope</th><th>Type</th><th class="r">Tx</th><th class="r">Period In</th><th class="r">Period Out</th><th class="r">Current Balance</th><th></th></tr></thead>
            <tbody>${(data.accounts || [])
              .map(
                (a) => `<tr>
                  <td><div class="row"><i class="dot" style="--c:${esc(a.color || "var(--accent)")}"></i><div><b>${esc(a.name)}</b><br><small class="mono">${esc(fmtIban(a.iban))}</small></div></div></td>
                  <td>${badge(a.scope, a.scope === "business" ? "b" : a.scope === "mixed" ? "xf" : "p")}</td>
                  <td><small>${esc(a.account_type)}</small></td>
                  <td class="r">${a.tx_count}</td>
                  <td class="r"><span class="am pos">+${money(a.income_cents, a.currency)}</span></td>
                  <td class="r"><span class="am neg">−${money(a.expense_cents, a.currency)}</span></td>
                  <td class="r">${amount(a.balance_cents, a.currency)}</td>
                  <td class="r nowrap">
                    <button type="button" class="btn sm ghost" data-act="filter-acct" data-id="${esc(a.id)}">Tx</button>
                    <button type="button" class="btn icon sm" data-act="edit-account" data-id="${esc(a.id)}" title="Edit account">${icon("edit")}</button>
                  </td>
                </tr>`,
              )
              .join("")}</tbody>
          </table>
        </div>
      </article>`;
  } else if (analyticsTab === "subscriptions") {
    const tags = data.tags || [];
    const recs = recurring.sort((a, b) => a.next_due.localeCompare(b.next_due));
    bodyHtml = `
      <div class="anGrid">
        <article class="card s6">
          <header><h2>Spending &amp; Income by Tag</h2><span class="grow"></span><small>${tags.length} tags</small></header>
          <div class="anTableWrap">
            <table class="anTable">
              <thead><tr><th>Tag</th><th class="r">Tx</th><th class="r">Spent</th><th class="r">Received</th><th></th></tr></thead>
              <tbody>${
                tags
                  .map(
                    (tg) => `<tr>
                      <td>${badge("#" + tg.tag, "ai")}</td>
                      <td class="r">${tg.tx_count}</td>
                      <td class="r">${tg.expense_cents ? `<span class="am neg">−${money(tg.expense_cents, cur)}</span>` : "—"}</td>
                      <td class="r">${tg.income_cents ? `<span class="am pos">+${money(tg.income_cents, cur)}</span>` : "—"}</td>
                      <td class="r"><button type="button" class="btn sm ghost" data-act="drill-tag" data-id="${esc(tg.tag)}">Tx</button></td>
                    </tr>`,
                  )
                  .join("") ||
                `<tr><td colspan="5">${empty("No tags in this period yet — run AI auto-tagger or add rules.")}</td></tr>`
              }</tbody>
            </table>
          </div>
        </article>
        <article class="card s6">
          <header>
            <div><h2>Recurring Bills &amp; Subscriptions</h2><small>Monthly burn: <b>${money(k.fixed_monthly_cents, cur)}/mo</b> (${money(k.fixed_monthly_cents * 12, cur)}/yr)</small></div>
          </header>
          <div class="stack">${
            recs
              .map(
                (r) => `<div class="due">
                  <div class="dt"><b>${r.next_due.slice(8)}</b><small>${r.next_due.slice(5, 7)}</small></div>
                  <div class="grow">
                    <div class="n">${esc(r.name)}</div>
                    <span class="m">${esc(r.frequency)} · ${esc(find(accounts, r.account_id)?.name || "")} ${r.price_change ? badge("Price changed", "wn") : ""} ${r.confirmed ? badge("Confirmed", "ok") : action("confirm", "Confirm", "sm", r.id)}</span>
                  </div>
                  ${amount(r.expected_amount_cents, r.currency)}
                  <button type="button" class="btn icon sm" data-act="del-rec" data-id="${esc(r.id)}" title="Remove recurring item">${icon("trash")}</button>
                </div>`,
              )
              .join("") || empty("No recurring bills detected yet")
          }</div>
        </article>
      </div>`;
  } else {
    const ins = data.insights || [];
    bodyHtml = `
      <article class="card">
        <header><h2>Financial Insights &amp; Anomaly Detection</h2><span class="grow"></span><small>Automatic checks on ${k.tx_count} transactions</small></header>
        <div class="stack">${
          ins
            .map(
              (item) => `<div class="insRow ${item.severity === "warning" ? "wn" : ""}">
                ${icon(item.severity === "warning" ? "alert" : "info")}
                <div class="grow"><b>${esc(item.title)}</b><small>${esc(item.detail)}</small></div>
                ${item.amount_cents ? amount(item.amount_cents, cur) : ""}
                ${item.kind === "duplicate" && item.merchant ? `<button type="button" class="btn sm" data-act="merchant-profile" data-merchant="${esc(item.merchant)}" title="Adjust duplicate detection sensitivity for ${esc(item.merchant)}">${icon("sliders")} Adjust check</button>` : ""}
                ${item.tx_id ? action("open-tx", "Inspect transaction", "sm", item.tx_id) : ""}
              </div>`,
            )
            .join("") || empty("Everything looks clean — no duplicate charges, large outliers, or budget overruns detected in this period.")
        }</div>
        ${
          k.untagged_count > 0
            ? `<div class="callout ai" style="margin-top:16px">${icon("spark")}<div class="grow"><b>${k.untagged_count} uncategorized transactions (${money(k.untagged_cents, cur)})</b><p>Categorizing these improves your category breakdown and tax exports.</p></div>${action("drill-untagged", "Review untagged", "sm")}${aiStatus?.configured ? action("ai-run-now", "Run AI auto-tagger", "sm primary") : ""}</div>`
            : ""
        }
      </article>`;
  }

  root.innerHTML = `
    <div class="rangebar">${rangeBarHTML(false)}</div>
    <div class="anSubNav" role="tablist">${subTabs
      .map(
        ([k, lbl, ic]) =>
          `<button type="button" role="tab" data-antab="${k}" aria-selected="${analyticsTab === k}">${icon(ic)}<span>${lbl}</span></button>`,
      )
      .join("")}</div>
    ${bodyHtml}`;

  bindRangeControls(root);
  root.querySelectorAll("[data-antab]").forEach((b) => {
    b.onclick = () => {
      analyticsTab = b.dataset.antab;
      renderAnalytics();
    };
  });
  root.querySelectorAll("[data-cpgroup]").forEach((b) => {
    b.onclick = run(async () => {
      cpGroupBy = b.dataset.cpgroup;
      await fetchAnalytics();
      renderAnalytics();
    });
  });
  const sortSel = $("#cpSortSel");
  if (sortSel)
    sortSel.onchange = () => {
      cpSort = sortSel.value;
      renderAnalytics();
    };
  const searchInp = $("#cpSearchInp");
  if (searchInp) {
    searchInp.oninput = () => {
      cpSearch = searchInp.value;
      const pos = searchInp.selectionStart;
      renderAnalytics();
      const nextInp = $("#cpSearchInp");
      if (nextInp) {
        nextInp.focus();
        nextInp.setSelectionRange(pos, pos);
      }
    };
  }
}

// ============================================================================
// TRANSACTIONS EXPLORER + BULK + FIXED INSPECTOR
// ============================================================================
function renderActiveChips() {
  const box = $("#activeChips");
  const chips = [];
  if (extraFilter.iban)
    chips.push(
      `<span class="bd in">IBAN: ${esc(fmtIban(extraFilter.iban))}<button type="button" class="xbtn" data-act="clear-extra" data-id="iban">×</button></span>`,
    );
  if (extraFilter.merchant)
    chips.push(
      `<span class="bd in">Merchant: ${esc(extraFilter.merchant)}<button type="button" class="xbtn" data-act="clear-extra" data-id="merchant">×</button></span>`,
    );
  if (extraFilter.tag)
    chips.push(
      `<span class="bd ai">#${esc(extraFilter.tag)}<button type="button" class="xbtn" data-act="clear-extra" data-id="tag">×</button></span>`,
    );
  box.hidden = !chips.length;
  box.innerHTML = chips.join("");
}

function renderBulkBar() {
  const bar = $("#txBulkBar");
  const visible = new Set(rows.map((r) => r.id));
  for (const id of [...selectedTx]) if (!visible.has(id)) selectedTx.delete(id);
  const n = selectedTx.size;
  if (!n) {
    bar.hidden = true;
    bar.innerHTML = "";
    return;
  }
  const allPicked = rows.length > 0 && n === rows.length;
  bar.hidden = false;
  bar.innerHTML = `
    <strong>${n} selected</strong>
    <button type="button" class="btn sm ghost" data-act="bulk-toggle-all">${allPicked ? "None" : "Select all"}</button>
    <select id="bulkCatSel" class="miniSel" aria-label="Bulk category"><option value="">Set category…</option>${options(categories, "")}</select>
    <button type="button" class="btn sm" data-act="bulk-categorize">Apply cat</button>
    <select id="bulkRelSel" class="miniSel" aria-label="Bulk scope">${RELEVANCE_OPTIONS.map(([k, l]) => `<option value="${k}">${esc(l)}</option>`).join("")}</select>
    <button type="button" class="btn sm" data-act="bulk-relevance">Apply scope</button>
    <button type="button" class="btn sm" data-act="bulk-retag">${icon("spark")} Re-run AI</button>
    <button type="button" class="btn sm ghost" data-act="bulk-reset">${icon("undo")} Reset override</button>
    <span class="grow"></span>
    <button type="button" class="btn icon sm" data-act="bulk-clear" aria-label="Clear selection">${icon("x")}</button>`;
}

function buildTxQuery(more = false) {
  return new URLSearchParams({
    q: $("#q").value,
    scope,
    account_id: $("#fAcc").value,
    category_id: $("#fCat").value,
    direction: $("#fDir").value,
    business_relevance: $("#fRel").value,
    sort: $("#fSort").value,
    from: $("#fFrom").value,
    to: $("#fTo").value,
    untagged: $("#fUn").ariaPressed,
    counterparty_iban: extraFilter.iban,
    merchant: extraFilter.merchant,
    tag: extraFilter.tag,
    cursor: more && next ? next : "",
  });
}

async function transactions(more = false) {
  const version = ++sequence;
  const q = buildTxQuery(more);
  const result = await api("transactions?" + q);
  if (version !== sequence) return;
  next = result.next_cursor;
  txSummary = result.summary || null;
  rows = more ? [...rows, ...result.transactions] : result.transactions;
  const hasFilter = Boolean(
    $("#q").value ||
      $("#fAcc").value ||
      $("#fCat").value ||
      $("#fDir").value ||
      $("#fRel").value ||
      $("#fFrom").value ||
      $("#fTo").value ||
      $("#fUn").ariaPressed === "true" ||
      extraFilter.iban ||
      extraFilter.merchant ||
      extraFilter.tag,
  );
  $("#fReset").hidden = !hasFilter;
  $("#qmeta").textContent = (txSummary?.total_count ?? rows.length) + "";
  renderActiveChips();

  const sumEl = $("#txSummary");
  if (txSummary && txSummary.total_count > 0) {
    sumEl.hidden = false;
    const cur = rows[0]?.currency || "EUR";
    sumEl.innerHTML = `<span><b>${txSummary.total_count}</b> matching</span><span>In: <b class="pos">+${money(txSummary.income_cents, cur)}</b></span><span>Out: <b class="neg">${money(txSummary.expense_cents, cur)}</b></span><span>Net: <b>${money(txSummary.net_cents, cur)}</b></span>`;
  } else {
    sumEl.hidden = true;
  }

  renderTxRows();
}

function renderTxRows() {
  renderBulkBar();
  const allPicked = rows.length > 0 && selectedTx.size === rows.length;
  $("#tbl").innerHTML =
    `<div class="th"><input type="checkbox" id="pickAllTx" ${allPicked ? "checked" : ""} aria-label="Select all"><span>Date</span><span>Counterparty · Purpose</span><span class="c-a">Account</span><span class="c-c">Category</span><span>Scope</span><span class="r">Amount</span></div>` +
    (rows
      .map((t) => {
        const picked = selectedTx.has(t.id);
        const cat = find(categories, t.category_id);
        return `<div class="trWrap ${picked ? "picked" : ""}">
          <input type="checkbox" class="txPick" data-pick="${esc(t.id)}" ${picked ? "checked" : ""} aria-label="Select transaction">
          <button type="button" class="tr" data-act="inspect" data-id="${t.id}">
            <i class="rail" style="--c:var(--scope-${t.account_scope === "business" ? "business" : "private"})"></i>
            <div class="c-d">${t.booking_date.slice(5)}<br><small>${t.booking_date.slice(0, 4)}</small></div>
            <div class="c-m"><div class="cp"><span>${esc(t.normalized_merchant || t.counterparty_name || "—")}</span>${t.counterparty_iban ? `<small class="mono muted">${esc(t.counterparty_iban.slice(-6))}</small>` : ""}</div><div class="pu">${esc(t.purpose)}</div></div>
            <div class="c-a">${esc(find(accounts, t.account_id)?.name)}</div>
            <div class="c-c"><span>${esc(cat?.name || "Untagged")}</span>${t.llm_status === "tagged" ? badge("AI", "ai") : t.llm_status === "manual_override" ? badge("Manual", "in") : ""}</div>
            <div class="c-b">${badge(t.account_scope, t.account_scope === "business" ? "b" : t.account_scope === "mixed" ? "xf" : "p")}${t.business_relevance !== "none" ? badge(t.business_relevance === "auto_business" ? "Business" : t.business_relevance === "split" ? `Split ${t.business_share_bps / 100}%` : t.business_relevance, "xf") : ""}${t.status === "pending" ? badge("Bank pending", "wn") : ""}</div>
            <div class="c-amt">${amount(t.amount_cents, t.currency)}${t.fee_cents ? `<small>Fee ${money(t.fee_cents, t.currency)}</small>` : ""}</div>
          </button>
        </div>`;
      })
      .join("") || empty("No matching transactions"));
  $("#tfoot").innerHTML =
    `Showing ${rows.length} of ${txSummary?.total_count ?? rows.length} transactions ${next ? action("more", "Load more", "sm") : ""}`;

  const pickAll = $("#pickAllTx");
  if (pickAll) {
    pickAll.onchange = () => {
      if (pickAll.checked) rows.forEach((r) => selectedTx.add(r.id));
      else selectedTx.clear();
      renderTxRows();
    };
  }
  all(".txPick").forEach((cb) => {
    cb.onchange = () => {
      if (cb.checked) selectedTx.add(cb.dataset.pick);
      else selectedTx.delete(cb.dataset.pick);
      renderTxRows();
    };
  });
}

async function inspect(id) {
  const t = await api("transactions/" + id);
  const acct = find(accounts, t.account_id);
  const el = $("#insp");
  el.hidden = false;
  const isSplit = t.business_relevance === "split";
  const initialBps = isSplit ? (t.business_share_bps ?? 5000) : 0;
  const isManual = t.llm_status === "manual_override";

  const merchantLabel = t.normalized_merchant || t.counterparty_name || "";
  el.innerHTML = `<header>
      <div class="row"><small class="grow">${t.booking_date}${t.value_date && t.value_date !== t.booking_date ? ` (val ${t.value_date})` : ""} · ${esc(acct?.name || "")}</small>${acct ? action("edit-account", icon("edit"), "icon sm", acct.id) : ""}${action("close", icon("x"), "icon")}</div>
      <div class="row smGap wrap">
        <h2 class="grow">${esc(merchantLabel || "Transaction")}</h2>
        ${merchantLabel ? `<button type="button" class="btn sm ghost" data-act="merchant-profile" data-merchant="${esc(merchantLabel)}" data-iban="${esc(t.counterparty_iban || "")}" title="Open merchant profile & duplicate check settings">${icon("sliders")} Merchant profile</button>` : ""}
      </div>
      <div class="big">${amount(t.amount_cents, t.currency)}</div>
      ${t.counterparty_iban ? `<div class="row smGap"><code class="mono muted">${esc(fmtIban(t.counterparty_iban))}</code><button type="button" class="btn icon xs" data-act="copy-iban" data-id="${esc(t.counterparty_iban)}" title="Copy IBAN">${icon("copy")}</button><button type="button" class="btn sm ghost" data-act="drill-cp" data-iban="${esc(t.counterparty_iban)}" data-merchant="${esc(merchantLabel)}">All from IBAN</button></div>` : ""}
      <p>${esc(t.purpose)}</p>
    </header>
    <div class="ibody">
      <div class="row wrap">
        ${t.status === "pending" ? badge("Bank pending", "wn") : badge("Booked", "ok")}
        ${badge(llmStatusLabel(t), llmStatusTone(t))}
        ${t.possible_prompt_injection ? badge("Possible prompt injection", "dg") : ""}
        ${t.linked_transfer_tx_id ? action("inspect", "Linked transfer", "sm", t.linked_transfer_tx_id) : ""}
      </div>
      <div class="row wrap">
        <button type="button" class="btn sm tone" data-act="retag-tx" data-id="${esc(id)}">${icon("spark")} Re-run AI</button>
        ${isManual ? `<button type="button" class="btn sm" data-act="reset-tx" data-id="${esc(id)}" title="Clear manual override and revert to rule/AI classification">${icon("undo")} Reset override</button>` : ""}
      </div>
      <form id="edit">
        ${field("Merchant", "normalized_merchant", t.normalized_merchant || t.counterparty_name, "text", "")}
        <label class="field"><span>Category</span><select name="category_id"><option value="">Untagged</option>${options(categories, t.category_id)}</select></label>
        ${field("Tags (comma-separated)", "tags", (t.tags || []).join(", "), "text", "")}
        <label class="field"><span>Business relevance (account is ${esc(t.account_scope)})</span>
          <select name="business_relevance" id="relevance">${RELEVANCE_OPTIONS.map(([k, l]) => `<option value="${k}" ${t.business_relevance === k ? "selected" : ""}>${esc(l)}</option>`).join("")}</select>
        </label>
        <div class="share" id="splitWrap" ${isSplit ? "" : "hidden"}>
          <div class="top">Business share <output id="pct"></output></div>
          <input aria-label="Business share %" type="range" class="rng" id="bps" min="0" max="10000" step="100" value="${initialBps}">
          <div class="row wrap smGap">
            ${[2000, 3000, 5000, 7000, 8000].map((v) => `<button type="button" class="rpill" data-bps="${v}">${v / 100}%</button>`).join("")}
          </div>
          <small id="splitPreview"></small>
        </div>
        <div class="row wrap">
          <button class="btn primary grow">Save changes</button>
          <button name="pin" class="btn">${icon("pin")} Save &amp; pin rule</button>
        </div>
        <div class="row wrap">
          ${action("deposit", "Mark as Privateinlage", "sm ghost", id)}
          ${!t.linked_transfer_tx_id ? action("del-tx", icon("trash") + " Delete", "sm ghost danger", id) : ""}
        </div>
      </form>
      <details><summary>Raw bank metadata</summary><pre>${esc(JSON.stringify(t.raw_payload, null, 2))}</pre></details>
    </div>`;

  const relSel = $("#relevance");
  const splitWrap = $("#splitWrap");
  const slider = $("#bps");
  const splitPreview = $("#splitPreview");

  function updateSplitUI() {
    const splitOn = relSel.value === "split";
    splitWrap.hidden = !splitOn;
    if (!splitOn) return;
    const bps = Number(slider.value) || 0;
    const pct = bps / 100 + "%";
    $("#pct").value = pct;
    slider.style.setProperty("--s", pct);
    const biz = Math.round((t.amount_cents * bps) / 10000);
    const priv = t.amount_cents - biz;
    splitPreview.textContent = `Business: ${money(biz, t.currency)} · Private: ${money(priv, t.currency)}`;
  }

  relSel.onchange = () => {
    if (relSel.value === "split" && Number(slider.value) === 0) {
      slider.value = "5000";
    }
    updateSplitUI();
  };
  slider.oninput = updateSplitUI;
  splitWrap.querySelectorAll("[data-bps]").forEach((b) => {
    b.onclick = () => {
      slider.value = b.dataset.bps;
      updateSplitUI();
    };
  });
  updateSplitUI();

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
      notice("Saved & pinned as automation rule");
    } else {
      notice("Transaction updated");
    }
    await transactions();
    await inspect(id);
  });
}

// ============================================================================
// RULES, CATEGORIES & AI AUTO-TAGGING
// ============================================================================
function renderRulesAndAI() {
  const root = $("#rulesRoot");
  const s = aiSettings || {
    ai_enabled: true,
    ai_provider_id: "",
    ai_model: "",
    auto_tag_on_import: true,
  };
  const st = aiStatus || {};
  const selectedProv = aiProviders.find((p) => p.id === s.ai_provider_id);
  const activeModel = s.ai_model || selectedProv?.default_model || "";
  const statusLabel = st.configured
    ? `${st.provider_name || selectedProv?.name || st.provider} · ${st.model || activeModel}`
    : "Not configured";
  const pct =
    st.running && st.total > 0
      ? Math.round((st.processed * 100) / st.total)
      : 0;

  root.innerHTML = `
    <div class="anGrid">
      <article class="card s6">
        <header>
          <div class="grow">
            <h2>AI Auto-Tagging</h2>
            <small>Automatically normalize merchants, assign categories, detect subscriptions, and add tags using a provider from Core → Settings → AI.</small>
          </div>
          ${badge(statusLabel, st.configured ? "ok" : "wn")}
        </header>
        <div class="statStrip">
          <div><small>Untagged</small><b>${st.untagged ?? 0}</b></div>
          <div><small>AI Tagged</small><b>${st.tagged ?? 0}</b></div>
          <div><small>Manual</small><b>${st.manual_override ?? 0}</b></div>
          <div><small>Pending / Skipped</small><b>${(st.pending ?? 0) + (st.skipped ?? 0)}</b></div>
        </div>
        ${
          st.running
            ? `<div class="callout ai"><div class="grow"><b>AI tagging in progress… ${st.processed} / ${st.total} (${pct}%)</b><div class="track" style="margin-top:6px"><span class="f" style="background:var(--ai);width:${pct}%"></span></div></div></div>`
            : ""
        }
        ${st.last_error ? `<div class="callout dg">${icon("alert")}<div class="grow"><b>Last AI error</b><p>${esc(st.last_error)}</p></div></div>` : ""}
        ${
          aiProviders.length === 0
            ? `<div class="callout">${icon("plug")}<div class="grow"><b>No AI providers configured in Core yet</b><p>Add Ollama, OpenRouter, OpenAI, Claude, or Gemini under Settings → AI first.</p></div><button type="button" class="btn sm primary" data-act="open-core-ai">Open Core AI Settings</button></div>`
            : ""
        }
        <div class="row wrap" style="margin:12px 0">
          <button type="button" class="btn primary" data-act="ai-run-now" ${st.running ? "disabled" : ""}>${icon("spark")} Run AI on untagged (${st.untagged ?? 0})</button>
          <button type="button" class="btn" data-act="rules-run-all">${icon("pin")} Run all rules retroactively</button>
        </div>
        <form id="aiConfigForm" class="stack">
          <div class="cols">
            <label class="chk"><input type="checkbox" name="ai_enabled" ${s.ai_enabled ? "checked" : ""}> Enable AI auto-tagging</label>
            <label class="chk"><input type="checkbox" name="auto_tag_on_import" ${s.auto_tag_on_import ? "checked" : ""}> Auto-tag newly synced transactions</label>
          </div>
          <div class="cols">
            <label class="field"><span>AI Provider</span>
              <select name="ai_provider_id" id="aiProvSel">
                <option value="">Select a Core AI provider…</option>
                ${aiProviders
                  .map(
                    (p) =>
                      `<option value="${esc(p.id)}" ${s.ai_provider_id === p.id ? "selected" : ""}>${esc(p.name)} (${esc(p.kind)} · ${p.is_local ? "Local" : "Cloud"})</option>`,
                  )
                  .join("")}
              </select>
            </label>
            ${field("Model", "ai_model", activeModel, "text", `list="aiModelList" placeholder="${esc(selectedProv?.default_model || "Select or type model ID")}"`)}
          </div>
          <datalist id="aiModelList"></datalist>
          <div class="row wrap">
            <button class="btn primary" ${aiProviders.length === 0 ? "disabled" : ""}>Save AI settings</button>
            <button type="button" class="btn" data-act="ai-load-models" ${aiProviders.length === 0 ? "disabled" : ""}>Load models</button>
            <button type="button" class="btn ghost" data-act="ai-test" ${aiProviders.length === 0 ? "disabled" : ""}>Test connection</button>
            <button type="button" class="btn ghost" data-act="open-core-ai">${icon("sliders")} Manage AI providers</button>
          </div>
        </form>
      </article>

      <article class="card s6">
        <header>
          <div class="grow"><h2>Categories &amp; Monthly Budgets</h2><small>Used by Analytics, budgets, rules, and the AI tagger.</small></div>
          ${action("edit-category", icon("plus") + " Add category", "sm primary")}
        </header>
        <div class="stack">${
          categories
            .map(
              (c, idx) => `<div class="arow">
                <div class="row">
                  <i class="dot" style="--c:${catColor(c, idx)}"></i>
                  <div class="grow">
                    <b>${esc(c.name)}</b>
                    <small>${badge(c.scope, c.scope === "business" ? "b" : c.scope === "private" ? "p" : "")} ${c.monthly_budget_cents ? `Budget ${money(c.monthly_budget_cents, c.currency)}/mo` : "No budget"}</small>
                  </div>
                </div>
                <div class="row smGap">
                  <button type="button" class="btn icon sm" data-act="edit-category" data-id="${esc(c.id)}" title="Edit category">${icon("edit")}</button>
                  <button type="button" class="btn icon sm danger" data-act="del-category" data-id="${esc(c.id)}" title="Delete category">${icon("trash")}</button>
                </div>
              </div>`,
            )
            .join("") || empty("No categories yet")
        }</div>
      </article>

      <article class="card s12">
        <header>
          <div class="grow"><h2>Automation Rules</h2><small>Rules run before AI (highest priority first) and match by Counterparty IBAN or substring in counterparty/purpose.</small></div>
          ${action("edit-rule", icon("plus") + " Add rule", "sm primary")}
        </header>
        <div class="anTableWrap">
          <table class="anTable">
            <thead><tr><th>Prio</th><th>Match (IBAN / Text)</th><th>Merchant</th><th>Category</th><th>Tags</th><th>Relevance</th><th></th></tr></thead>
            <tbody>${
              rules
                .map(
                  (r) => `<tr>
                    <td>${r.priority}</td>
                    <td>${r.counterparty_iban ? `<code class="mono">${esc(fmtIban(r.counterparty_iban))}</code>` : ""}${r.counterparty_iban && r.substring ? "<br>" : ""}${r.substring ? `<span>contains “${esc(r.substring)}”</span>` : ""}</td>
                    <td>${esc(r.normalized_merchant || "—")}</td>
                    <td>${esc(find(categories, r.category_id)?.name || "—")}</td>
                    <td>${(r.tags || []).map((t) => badge("#" + t, "ai")).join(" ") || "—"}</td>
                    <td>${r.business_relevance ? badge(r.business_relevance === "split" ? `Split ${r.business_share_bps / 100}%` : r.business_relevance, "xf") : "—"}</td>
                    <td class="r nowrap">
                      <button type="button" class="btn icon sm" data-act="edit-rule" data-id="${esc(r.id)}" title="Edit rule">${icon("edit")}</button>
                      <button type="button" class="btn icon sm danger" data-act="del-rule" data-id="${esc(r.id)}" title="Delete rule">${icon("trash")}</button>
                    </td>
                  </tr>`,
                )
                .join("") ||
              `<tr><td colspan="7">${empty("No rules yet — add one here or click 'Save & pin rule' on any transaction.")}</td></tr>`
            }</tbody>
          </table>
        </div>
      </article>
    </div>`;

  const provSel = $("#aiProvSel");
  const aiForm = $("#aiConfigForm");
  provSel.onchange = () => {
    const picked = aiProviders.find((p) => p.id === provSel.value);
    if (picked?.default_model) {
      aiForm.elements.ai_model.value = picked.default_model;
      aiForm.elements.ai_model.placeholder = picked.default_model;
    }
    $("#aiModelList").innerHTML = "";
  };
  aiForm.onsubmit = run(async (e) => {
    const f = e.target;
    const payload = {
      ai_enabled: f.elements.ai_enabled.checked,
      auto_tag_on_import: f.elements.auto_tag_on_import.checked,
      ai_provider_id: f.elements.ai_provider_id.value,
      ai_model: f.elements.ai_model.value.trim(),
      ai_provider: aiSettings?.ai_provider || "ollama",
      ollama_url: aiSettings?.ollama_url || "",
      ollama_model: aiSettings?.ollama_model || "qwen3.5:4b",
      openai_base_url: aiSettings?.openai_base_url || "",
      openai_model: aiSettings?.openai_model || "gpt-4o-mini",
    };
    aiSettings = await api("settings/ai", "PUT", payload);
    aiStatus = await api("ai/status");
    renderRulesAndAI();
    notice("AI settings saved");
  });
}

// ============================================================================
// MODALS: Merchant Profile, Account Editor, Category Editor, Rule Editor, Manual Entry
// ============================================================================
async function openMerchantProfile(name, iban = "") {
  const q = new URLSearchParams();
  if (name) q.set("name", name);
  if (iban) q.set("iban", iban);
  const data = await api("merchants/profile?" + q.toString());
  const prof = data.profile;
  const st = data.stats;
  const recent = data.recent_transactions || [];
  const cur = st.currency || "EUR";
  const primaryIban = (st.ibans || [])[0] || iban || "";

  openModal(
    `Merchant profile · ${esc(prof.display_name)}`,
    `<div class="mpBody stack">
      <div class="row wrap smGap">
        ${st.top_category_name ? badge(st.top_category_name, "in") : badge("Uncategorized")}
        ${(st.ibans || [])
          .map(
            (ib) =>
              `<code class="mono muted">${esc(fmtIban(ib))}</code><button type="button" class="btn icon xs" data-act="copy-iban" data-id="${esc(ib)}" title="Copy IBAN">${icon("copy")}</button>`,
          )
          .join("")}
        <span class="grow"></span>
        <button type="button" class="btn sm ghost" data-act="mp-drill-tx" data-iban="${esc(primaryIban)}" data-merchant="${esc(prof.display_name)}">All transactions</button>
        <button type="button" class="btn sm ghost" data-act="mp-create-rule" data-iban="${esc(primaryIban)}" data-merchant="${esc(prof.display_name)}">${icon("pin")} Create rule</button>
      </div>
      <div class="statStrip">
        <div><small>Total spent</small><b class="neg">${st.expense_cents ? "−" + money(st.expense_cents, cur) : "—"}</b></div>
        <div><small>Received</small><b class="pos">${st.income_cents ? "+" + money(st.income_cents, cur) : "—"}</b></div>
        <div><small>Net</small><b>${money(st.net_cents, cur)}</b></div>
        <div><small>${st.tx_count} tx · Avg/tx</small><b>${money(st.avg_cents, cur)}</b></div>
      </div>
      <form id="merchantProfileForm" class="stack">
        <div class="field">
          <span>Duplicate transaction detection sensitivity</span>
          <small>Controls how strictly Finance Hub flags possible double charges for <b>${esc(prof.display_name)}</b> in Insights.</small>
          <div class="dupGrid">
            ${DUP_CHECK_LEVELS.map(
              ([val, title, desc]) => `<label class="dupOpt ${prof.duplicate_check_level === val ? "on" : ""}">
                <input type="radio" name="duplicate_check_level" value="${val}" ${prof.duplicate_check_level === val ? "checked" : ""}>
                <div><b>${esc(title)}</b><small>${esc(desc)}</small></div>
              </label>`,
            ).join("")}
          </div>
        </div>
        <label class="field">
          <span>Notes (optional)</span>
          <input type="text" name="notes" value="${esc(prof.notes || "")}" placeholder="e.g. Amazon multi-item orders often share identical amounts" maxlength="500" autocomplete="off">
        </label>
        <div class="row">
          <small class="grow">${st.first_date ? `Active ${esc(st.first_date)} → ${esc(st.last_date)}` : "No booked history yet"}</small>
          <button type="button" class="btn" data-close>Close</button>
          <button class="btn primary">Save profile</button>
        </div>
      </form>
      ${
        recent.length
          ? `<div class="mpRecent">
              <h3>Recent transactions (${recent.length})</h3>
              <div class="mpTxList">${recent
                .map(
                  (tx) => `<button type="button" class="mpTxRow clickrow" data-act="mp-open-tx" data-id="${esc(tx.id)}">
                    <small class="nowrap">${esc(tx.booking_date)}</small>
                    <div class="grow">
                      <div class="pu">${esc(tx.purpose || tx.account_name)}</div>
                      <small class="muted">${esc(tx.account_name)}${tx.status === "pending" ? " · Bank pending" : ""}</small>
                    </div>
                    ${amount(tx.amount_cents, tx.currency)}
                  </button>`,
                )
                .join("")}</div>
            </div>`
          : ""
      }
    </div>`,
    true,
  );

  const form = $("#merchantProfileForm");
  form.querySelectorAll('input[name="duplicate_check_level"]').forEach((inp) => {
    inp.onchange = () => {
      form.querySelectorAll(".dupOpt").forEach((lbl) => lbl.classList.remove("on"));
      inp.closest(".dupOpt")?.classList.add("on");
    };
  });
  form.onsubmit = run(async (e) => {
    const f = e.target;
    const picked = f.querySelector('input[name="duplicate_check_level"]:checked')?.value || "normal";
    await api("merchants/profile", "PUT", {
      merchant_key: prof.merchant_key,
      display_name: prof.display_name,
      duplicate_check_level: picked,
      notes: f.elements.notes.value.trim(),
    });
    closeModal();
    if (view === "overview" || view === "analytics") {
      await fetchAnalytics();
      if (view === "analytics") renderAnalytics();
      else dashboard();
    }
    notice(`Saved merchant profile for "${prof.display_name}"`);
  });
}

function openAccountModal(id) {
  const a = find(accounts, id);
  if (!a) return;
  openModal(
    "Edit account",
    `<form id="accountEditForm" class="stack">
      ${field("Display name", "name", a.name)}
      <div class="cols">
        <label class="field"><span>Scope (Private / Business)</span><select name="scope">${scopes(a.scope)}</select></label>
        <label class="field"><span>Account type</span><select name="account_type">${ACCOUNT_TYPES.map(([k, l]) => `<option value="${k}" ${a.account_type === k ? "selected" : ""}>${esc(l)}</option>`).join("")}</select></label>
      </div>
      <div class="cols">
        ${field("IBAN", "iban", a.iban || "", "text", "")}
        ${field("Color", "color", a.color || (a.scope === "business" ? "#ffb38a" : "#7ec8ff"), "color", "")}
      </div>
      <div class="cols">
        ${field("Current balance (" + a.currency + ")", "balance_eur", (a.current_balance_cents / 100).toFixed(2), "number", 'step="0.01"')}
        <label class="chk" style="align-self:end;padding-bottom:8px"><input type="checkbox" name="archived" ${a.archived ? "checked" : ""}> Archive (hide from overview)</label>
      </div>
      <small>Changing scope between Private and Business automatically updates accounting feeds and internal transfer links (Privateinlage / Privatentnahme).</small>
      <div class="dfoot">
        <button type="button" class="btn" data-close>Cancel</button>
        <button class="btn primary">Save account</button>
      </div>
    </form>`,
  );
  $("#accountEditForm").onsubmit = run(async (e) => {
    const f = e.target;
    const payload = {
      name: f.elements.name.value.trim(),
      scope: f.elements.scope.value,
      account_type: f.elements.account_type.value,
      iban: f.elements.iban.value.trim(),
      color: f.elements.color.value,
      archived: f.elements.archived.checked,
      current_balance_cents: Math.round(
        Number(f.elements.balance_eur.value || 0) * 100,
      ),
    };
    await api("accounts/" + a.id, "PATCH", payload);
    closeModal();
    await load();
    notice(`Saved "${payload.name}" (${payload.scope})`);
  });
}

function openCategoryModal(id) {
  const c = id ? find(categories, id) : null;
  openModal(
    c ? "Edit category" : "New category",
    `<form id="catEditForm" class="stack">
      ${field("Category name", "name", c?.name || "")}
      <div class="cols">
        <label class="field"><span>Scope</span>
          <select name="scope">
            <option value="both" ${(c?.scope || "both") === "both" ? "selected" : ""}>Both (Private &amp; Business)</option>
            <option value="private" ${c?.scope === "private" ? "selected" : ""}>Private</option>
            <option value="business" ${c?.scope === "business" ? "selected" : ""}>Business</option>
          </select>
        </label>
        ${field("Color", "color", c?.color || CAT_COLORS[categories.length % CAT_COLORS.length], "color", "")}
      </div>
      <div class="cols">
        ${field("Monthly budget (EUR, blank = none)", "budget_eur", c?.monthly_budget_cents ? (c.monthly_budget_cents / 100).toFixed(2) : "", "number", 'step="0.01" min="0"')}
        ${field("EÜR / Tax hint (optional)", "default_euer_hint", c?.default_euer_hint || "", "text", "")}
      </div>
      <div class="dfoot">
        <button type="button" class="btn" data-close>Cancel</button>
        <button class="btn primary">Save category</button>
      </div>
    </form>`,
  );
  $("#catEditForm").onsubmit = run(async (e) => {
    const f = e.target;
    const rawBud = f.elements.budget_eur.value.trim();
    const payload = {
      name: f.elements.name.value.trim(),
      scope: f.elements.scope.value,
      color: f.elements.color.value,
      default_euer_hint: f.elements.default_euer_hint.value.trim() || null,
      monthly_budget_cents: rawBud ? Math.round(Number(rawBud) * 100) : null,
      currency: c?.currency || "EUR",
    };
    await api(
      c ? "categories/" + c.id : "categories",
      c ? "PATCH" : "POST",
      payload,
    );
    closeModal();
    await load();
    notice(c ? "Category updated" : "Category created");
  });
}

function openRuleModal(id, prefill = {}) {
  const r = id ? find(rules, id) : null;
  openModal(
    r ? "Edit automation rule" : "New automation rule",
    `<form id="ruleEditForm" class="stack">
      <div class="cols">
        ${field("Match Counterparty IBAN (optional)", "counterparty_iban", r?.counterparty_iban ?? prefill.iban ?? "", "text", 'placeholder="DE89..."')}
        ${field("Match text in name/purpose (optional)", "substring", r?.substring ?? prefill.substring ?? "", "text", 'placeholder="e.g. REWE, Hetzner"')}
      </div>
      <div class="cols">
        ${field("Set merchant name", "normalized_merchant", r?.normalized_merchant ?? prefill.merchant ?? "", "text", "")}
        ${field("Priority (higher runs first)", "priority", String(r?.priority ?? 10), "number", "")}
      </div>
      <div class="cols">
        <label class="field"><span>Assign category</span><select name="category_id"><option value="">Leave unchanged</option>${options(categories, r?.category_id || "")}</select></label>
        ${field("Tags (comma-separated)", "tags", (r?.tags || []).join(", "), "text", "")}
      </div>
      <div class="cols">
        <label class="field"><span>Business relevance</span>
          <select name="business_relevance" id="ruleRel">
            <option value="">Leave unchanged</option>
            ${RELEVANCE_OPTIONS.map(([k, l]) => `<option value="${k}" ${r?.business_relevance === k ? "selected" : ""}>${esc(l)}</option>`).join("")}
          </select>
        </label>
        <label class="field" id="ruleBpsWrap" ${r?.business_relevance === "split" ? "" : "hidden"}><span>Business share %</span><input type="number" name="share_pct" min="0" max="100" value="${r?.business_share_bps ? r.business_share_bps / 100 : 50}"></label>
      </div>
      <div class="dfoot">
        <button type="button" class="btn" data-close>Cancel</button>
        <button class="btn primary">Save rule</button>
      </div>
    </form>`,
  );
  $("#ruleRel").onchange = () => {
    $("#ruleBpsWrap").hidden = $("#ruleRel").value !== "split";
  };
  $("#ruleEditForm").onsubmit = run(async (e) => {
    const f = e.target;
    const rel = f.elements.business_relevance.value || null;
    const payload = {
      counterparty_iban: f.elements.counterparty_iban.value.trim() || null,
      substring: f.elements.substring.value.trim() || null,
      normalized_merchant: f.elements.normalized_merchant.value.trim() || null,
      priority: Number(f.elements.priority.value || 0),
      category_id: f.elements.category_id.value || null,
      tags: f.elements.tags.value
        .split(",")
        .map((x) => x.trim())
        .filter(Boolean),
      business_relevance: rel,
      business_share_bps:
        rel === "split" ? Math.round(Number(f.elements.share_pct.value || 50) * 100) : null,
    };
    if (!payload.counterparty_iban && !payload.substring) {
      throw Error("Provide at least an IBAN or a matching text substring.");
    }
    await api(r ? "rules/" + r.id : "rules", r ? "PATCH" : "POST", payload);
    closeModal();
    await load();
    notice(r ? "Rule updated" : "Rule created");
  });
}

function openAddTxModal() {
  if (!accounts.length) return notice("Create or sync an account first.", true);
  const today = new Date().toISOString().slice(0, 10);
  openModal(
    "Add manual transaction",
    `<form id="addTxForm" class="stack">
      <div class="cols">
        <label class="field"><span>Account</span><select name="account_id" required>${options(accounts.filter((a) => !a.archived), $("#fAcc").value)}</select></label>
        ${field("Booking date", "booking_date", today, "date")}
      </div>
      <div class="cols">
        ${field("Amount (negative = expense)", "amount_eur", "", "number", 'step="0.01" required placeholder="-42.50"')}
        ${field("Counterparty name", "counterparty_name", "", "text", "required")}
      </div>
      ${field("Counterparty IBAN (optional)", "counterparty_iban", "", "text", "")}
      ${field("Purpose / Verwendungszweck", "purpose", "", "text", "")}
      <div class="dfoot">
        <button type="button" class="btn" data-close>Cancel</button>
        <button class="btn primary">Add transaction</button>
      </div>
    </form>`,
  );
  $("#addTxForm").onsubmit = run(async (e) => {
    const f = e.target;
    const acct = find(accounts, f.elements.account_id.value);
    const payload = {
      account_id: f.elements.account_id.value,
      booking_date: f.elements.booking_date.value,
      amount_cents: Math.round(Number(f.elements.amount_eur.value) * 100),
      currency: acct?.currency || "EUR",
      counterparty_name: f.elements.counterparty_name.value.trim(),
      counterparty_iban: f.elements.counterparty_iban.value.trim(),
      purpose: f.elements.purpose.value.trim(),
      status: "booked",
    };
    await api("transactions", "POST", payload);
    closeModal();
    await load();
    notice("Transaction added");
  });
}

// ============================================================================
// ACCOUNTS & CONNECTIONS
// ============================================================================
function connectionsView() {
  const list = [
    ["accounts", "Accounts", `${accounts.length} accounts`, "wallet"],
    ...connections.map((c) => [
      c.id,
      c.name,
      c.status,
      c.kind === "paypal" ? "card" : "bank",
    ]),
    ["fints", "Add FinTS Bank", "FinTS 3.0", "bank"],
    ["paypal", "Add PayPal", "API v1", "card"],
    ["import", "Statement import", "CSV · CAMT.053 · MT940", "upload"],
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
    `<header><div class="grow"><h2>${bank ? (c ? esc(c.name) : "FinTS 3.0 Bank") : "PayPal · Transaction Search"}</h2><small>${bank ? "Decoupled pushTAN" : "OAuth 2.0 · Automatic 31-day windows"}</small></div>${c ? badge(c.status, c.status === "active" ? "ok" : "wn") : ""}${c && !c.syncing ? action("del-conn", icon("trash") + " Remove", "sm ghost danger", c.id) : ""}</header>
 ${c ? `<div class="stat"><div><small>Last sync</small>${c.last_sync_at ? stamp(c.last_sync_at) : "—"}</div><div><small>Failed sign-ins</small>${c.consecutive_auth_failures}</div><div>${tan ? action("tan", "Confirm pushTAN", "tone", tan.id) : c.syncing ? "Syncing…" : c.status === "auth_locked" ? "Sync paused" : action("one", "Sync now", "sm", c.id)}</div></div>` : ""}
 ${c?.last_error ? `<div class="breaker"><h3>${icon("lock")} Sync paused</h3><p>${esc(c.last_error)}</p></div>` : ""}
 <form id="setup" class="pane" autocomplete="off">
 ${bank ? `<div class="steps">${["Bank", "Login", "pushTAN", "Review"].map((x, i) => `<button type="button" data-step="${i}">${x}</button>`).join("")}</div>` : ""}
 <div class="stack" data-page>${bank ? field("Bankleitzahl (BLZ)", "institution_blz", c?.institution_blz, "text", 'required pattern="[0-9]{8}" inputmode="numeric"') + '<div id="lookup" class="note"></div>' + field("FinTS URL · verify with your bank", "fints_url", c?.fints_url, "url") : ""}
 ${field("Connection name", "name", c?.name || (bank ? "Sparkasse" : "PayPal"))}
 <label class="field"><span>Default scope for newly imported accounts</span><select name="scope">${scopes(c?.default_scope)}</select></label></div>
 ${
   bank
     ? `<div class="stack" data-page><div class="cols">${field("Legitimations-ID / Anmeldename", "login")}${field("Online banking PIN", "pin", "", "password")}</div>
 ${field("FinTS Produkt-ID", "fints_product_id", c?.fints_product_id)}
 <a href="https://www.fints.org/de/hersteller/produktregistrierung" target="_blank" rel="noopener">DK FinTS product registration ↗</a></div>
 <div class="stack" data-page><label class="field"><span>Approval method</span><select name="tan_mechanism"><option value="">Automatic · decoupled only</option><option value="921" ${c?.tan_mechanism === "921" ? "selected" : ""}>pushTAN · 921</option></select></label><div class="callout">${icon("phone")} Confirm each request in your bank’s pushTAN app, then resume here.</div></div>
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
  $("#panel").innerHTML = `
    <header><div class="grow"><h2>Accounts (${accounts.length})</h2><small>Switch any imported account between Private, Business, or Mixed, rename it, or edit its type &amp; color.</small></div></header>
    <div class="stack">${
      accounts
        .map(
          (a) => `<div class="arow richAcct">
            <div class="row grow">
              <i class="dot" style="--c:${esc(a.color || (a.scope === "business" ? "var(--scope-business)" : "var(--scope-private)"))}"></i>
              <div class="grow">
                <b>${esc(a.name)}${a.archived ? " " + badge("Archived") : ""}</b>
                <small class="mono">${esc(fmtIban(a.iban) || a.external_id || "Manual")} · ${esc(a.account_type)} · ${money(a.current_balance_cents, a.currency)}</small>
              </div>
            </div>
            <div class="row smGap wrap">
              <div class="seg sm" role="group" aria-label="Scope for ${esc(a.name)}">
                ${["private", "business", "mixed"]
                  .map(
                    (sc) =>
                      `<button type="button" data-quick-scope="${sc}" data-acct="${esc(a.id)}" aria-pressed="${a.scope === sc}">${sc[0].toUpperCase() + sc.slice(1)}</button>`,
                  )
                  .join("")}
              </div>
              <button type="button" class="btn sm ghost" data-act="edit-account" data-id="${esc(a.id)}">${icon("edit")} Edit</button>
              <button type="button" class="btn sm ghost" data-act="filter-acct" data-id="${esc(a.id)}">Tx</button>
            </div>
          </div>`,
        )
        .join("") || empty("No accounts yet — connect a bank or add a manual account below.")
    }</div>
    <hr class="sepLine">
    <h3>Add manual account</h3>
    <form id="manual" class="cols">
      ${field("Account name", "name")}
      ${field("IBAN (optional)", "iban", "", "text", "")}
      ${field("Currency", "currency", "EUR", "text", 'pattern="[A-Z]{3}" required')}
      <label class="field"><span>Type</span><select name="account_type">${ACCOUNT_TYPES.map(([k, l]) => `<option value="${k}">${esc(l)}</option>`).join("")}</select></label>
      <label class="field"><span>Scope</span><select name="scope">${scopes("private")}</select></label>
      <button class="btn primary" style="align-self:end">Create account</button>
    </form>`;

  all("[data-quick-scope]").forEach((btn) => {
    btn.onclick = run(async () => {
      const id = btn.dataset.acct;
      const nextScope = btn.dataset.quickScope;
      await api("accounts/" + id, "PATCH", { scope: nextScope });
      await load();
      notice("Account scope updated to " + nextScope);
    });
  });
  $("#manual").onsubmit = run(async (e) => {
    await api("accounts", "POST", fields(e.target));
    await load();
    notice("Manual account created");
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
 <form id="upload"><div class="cols"><label class="field"><span>Destination</span><select required name="account_id">${options(accounts.filter((a) => !a.archived))}</select></label><label class="field"><span>Format</span><select name="format">${formats.map((f) => `<option value="${f}">${f.replace("_", " ")}</option>`).join("")}</select></label></div>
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

// ============================================================================
// GLOBAL EVENT DISPATCHER
// ============================================================================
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
          case "del-conn":
            if (confirm("Remove this bank connection? Imported accounts and transactions stay intact.")) {
              await api("connections/" + id, "DELETE");
              panel = "accounts";
              await load();
              notice("Connection removed");
            }
            break;
          case "go-analytics":
            analyticsTab = id || "categories";
            await navigate("analytics");
            break;
          case "go-rules":
            await navigate("rules");
            break;
          case "edit-account":
            openAccountModal(id);
            break;
          case "edit-category":
            openCategoryModal(id);
            break;
          case "del-category":
            if (confirm("Delete this category? Transactions in it become Untagged.")) {
              await api("categories/" + id, "DELETE");
              await load();
              notice("Category deleted");
            }
            break;
          case "edit-rule":
            openRuleModal(id);
            break;
          case "del-rule":
            if (confirm("Delete this automation rule?")) {
              await api("rules/" + id, "DELETE");
              await load();
              notice("Rule deleted");
            }
            break;
          case "merchant-profile":
            await openMerchantProfile(el.dataset.merchant || "", el.dataset.iban || "");
            break;
          case "mp-drill-tx":
            closeModal();
            await drillToTransactions(
              el.dataset.merchant
                ? { merchant: el.dataset.merchant }
                : { iban: el.dataset.iban || "" },
            );
            break;
          case "mp-create-rule":
            closeModal();
            openRuleModal("", {
              iban: el.dataset.iban || "",
              substring: el.dataset.iban ? "" : el.dataset.merchant || "",
              merchant: el.dataset.merchant || "",
            });
            break;
          case "mp-open-tx":
            closeModal();
            await navigate("tx");
            await inspect(id);
            break;
          case "rule-from-cp":
            openRuleModal("", {
              iban: el.dataset.iban || "",
              substring: el.dataset.iban ? "" : el.dataset.merchant || "",
              merchant: el.dataset.merchant || "",
            });
            break;
          case "filter-acct":
            await drillToTransactions({ account_id: id });
            break;
          case "drill-cat":
            await drillToTransactions(id ? { category_id: id } : { untagged: true });
            break;
          case "drill-cp":
            await drillToTransactions(
              el.dataset.iban
                ? { iban: el.dataset.iban }
                : { merchant: el.dataset.merchant || "" },
            );
            break;
          case "drill-tag":
            await drillToTransactions({ tag: id });
            break;
          case "drill-untagged":
            await drillToTransactions({ untagged: true });
            break;
          case "open-tx":
            await navigate("tx");
            await inspect(id);
            break;
          case "clear-extra":
            extraFilter[id] = "";
            await transactions();
            break;
          case "copy-iban":
            await copyText(id, "IBAN");
            break;
          case "add-tx":
            openAddTxModal();
            break;
          case "export-csv": {
            const q = buildTxQuery(false);
            q.delete("cursor");
            window.open("../transactions/export.csv?" + q.toString(), "_blank");
            break;
          }
          case "more":
            await transactions(true);
            break;
          case "untagged":
            el.ariaPressed = el.ariaPressed === "true" ? "false" : "true";
            await transactions();
            break;
          case "reset":
            for (const sel of ["#q", "#fAcc", "#fCat", "#fDir", "#fRel", "#fFrom", "#fTo"])
              $(sel).value = "";
            $("#fSort").value = "date_desc";
            $("#fUn").ariaPressed = "false";
            extraFilter = { iban: "", merchant: "", tag: "" };
            selectedTx.clear();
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
            notice("Marked as Privateinlage");
            break;
          case "reset-tx":
            await api("transactions/" + id + "/reset", "POST", { clear_fields: true });
            await transactions();
            await inspect(id);
            notice("Manual override reset");
            break;
          case "retag-tx":
            await api("transactions/" + id + "/retag", "POST", {});
            await transactions();
            await inspect(id);
            notice("AI re-tagging complete");
            break;
          case "del-tx":
            if (confirm("Delete this transaction permanently?")) {
              await api("transactions/" + id, "DELETE");
              $("#insp").hidden = true;
              await load();
              notice("Transaction deleted");
            }
            break;
          case "bulk-toggle-all":
            if (selectedTx.size === rows.length) selectedTx.clear();
            else rows.forEach((r) => selectedTx.add(r.id));
            renderTxRows();
            break;
          case "bulk-clear":
            selectedTx.clear();
            renderTxRows();
            break;
          case "bulk-categorize": {
            const catId = $("#bulkCatSel").value || null;
            const res = await api("transactions/bulk", "POST", {
              ids: [...selectedTx],
              action: "categorize",
              category_id: catId,
            });
            selectedTx.clear();
            await transactions();
            notice(`Updated category on ${res.updated} transactions`);
            break;
          }
          case "bulk-relevance": {
            const rel = $("#bulkRelSel").value;
            const res = await api("transactions/bulk", "POST", {
              ids: [...selectedTx],
              action: "relevance",
              business_relevance: rel,
              business_share_bps: rel === "split" ? 5000 : null,
            });
            selectedTx.clear();
            await transactions();
            notice(`Updated scope on ${res.updated} transactions`);
            break;
          }
          case "bulk-reset": {
            const res = await api("transactions/bulk", "POST", {
              ids: [...selectedTx],
              action: "reset",
            });
            selectedTx.clear();
            await transactions();
            notice(`Reset overrides on ${res.updated} transactions`);
            break;
          }
          case "bulk-retag": {
            const res = await api("transactions/bulk", "POST", {
              ids: [...selectedTx],
              action: "retag",
            });
            selectedTx.clear();
            await transactions();
            notice(`AI tagged ${res.updated} transactions`);
            break;
          }
          case "ai-run-now": {
            const res = await api("ai/run", "POST", {
              only_untagged: true,
              include_skipped: true,
              limit: 250,
            });
            if (!res.queued) {
              notice("No untagged transactions left to process.");
            } else {
              notice(`Started AI auto-tagging for ${res.queued} transactions…`);
              aiStatus = await api("ai/status");
              if (view === "rules") renderRulesAndAI();
              scheduleAIPoll(1000);
            }
            break;
          }
          case "rules-run-all": {
            const res = await api("rules/run", "POST", {});
            await load();
            notice(`Rules scanned ${res.scanned} · updated ${res.updated} transactions`);
            break;
          }
          case "open-core-ai":
            if (window.parent && window.parent !== window) {
              window.parent.postMessage(
                { type: "finalcloud:navigate", path: "/settings/assistant" },
                location.origin,
              );
            } else {
              location.href = "/settings/assistant";
            }
            break;
          case "ai-load-models": {
            const pid = $("#aiProvSel")?.value || "";
            if (!pid) {
              notice("Select an AI provider first", true);
              break;
            }
            const res = await api("ai/models?provider_id=" + encodeURIComponent(pid));
            $("#aiModelList").innerHTML = (res.models || [])
              .map((m) => `<option value="${esc(m)}"></option>`)
              .join("");
            notice(`Loaded ${(res.models || []).length} models`);
            break;
          }
          case "ai-test": {
            const pid = $("#aiProvSel")?.value || "";
            const model = $("#aiConfigForm")?.elements.ai_model.value.trim() || "";
            if (!pid) {
              notice("Select an AI provider first", true);
              break;
            }
            const res = await api("ai/test", "POST", { provider_id: pid, model });
            if (Array.isArray(res.models)) {
              $("#aiModelList").innerHTML = res.models
                .map((m) => `<option value="${esc(m)}"></option>`)
                .join("");
            }
            notice(
              `${res.message || "Connected"}${res.elapsed_ms ? ` (${res.elapsed_ms} ms)` : ""}`,
              res.ok === false,
            );
            break;
          }
          case "confirm":
            await api("recurring/" + id, "PATCH", { confirmed: true });
            await load();
            break;
          case "del-rec":
            await api("recurring/" + id, "DELETE");
            await load();
            break;
        }
      } finally {
        el.disabled = false;
      }
    })(e);
});

window.addEventListener("message", (e) => {
  if (e.origin !== location.origin || e.source !== window.parent) return;
  if (e.data?.type === "finalcloud:settings-section") {
    const sec = e.data.section;
    if (sec === "ai" || sec === "categories") {
      run(() => navigate("rules"))();
    } else {
      panel = sec === "connections" ? "fints" : sec || "accounts";
      run(() => navigate("conn"))();
    }
  }
});

let timer;
$("#q").oninput = () => {
  clearTimeout(timer);
  timer = setTimeout(
    run(() => transactions()),
    180,
  );
};
for (const sel of ["#fAcc", "#fCat", "#fDir", "#fRel", "#fSort", "#fFrom", "#fTo"])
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
