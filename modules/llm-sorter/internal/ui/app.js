import { $, api, esc, fields, notice, run, stamp } from "./skin.js";

const config = $("#config"),
  f = config.elements;
const DEFAULT_CATEGORIES = [
  { name: "package", description: "Shipping notifications, parcel tracking, deliveries" },
  { name: "invoice", description: "Bills, invoices, receipts, payment confirmations" },
  { name: "appointment", description: "Meetings, bookings, calendar invites, travel reservations" },
  { name: "security_code", description: "2FA codes, OTPs, login alerts, password resets" },
  { name: "newsletter", description: "Marketing, digests, product updates, subscriptions" },
  { name: "personal", description: "Direct messages from people, friends, family, colleagues" },
  { name: "spam", description: "Unsolicited spam, scams, phishing, prize or lottery frauds" },
  { name: "other", description: "Everything that does not fit another category" },
];

let state,
  drafts,
  categories = [],
  savedSnapshot = "",
  revision = 0,
  activityID,
  pullTimer,
  wasPulling = false;
const fmtBytes = (b) =>
  b >= 1e9
    ? (b / 1e9).toFixed(2) + " GB"
    : b >= 1e6
      ? (b / 1e6).toFixed(0) + " MB"
      : b > 0
        ? (b / 1e3).toFixed(0) + " KB"
        : "";
const providerName = (p) => (p === "ollama" ? "Ollama" : "OpenAI");
function status(s) {
  state = s;
  $("#state").textContent = s.consumer_ready ? "Listening" : "Waiting";
  $("#state").className = "badge " + (s.consumer_ready ? "accent" : "warn");
  $("#active").textContent = providerName(s.provider) + " · " + s.model;
  $("#counts").textContent =
    s.processed + " processed · " + s.retries + " retries";
}

function activity({ recent, summary }) {
  $("#totals").textContent =
    summary.total + " recent · " + summary.suspicious + " flagged";
  const id = recent[0]?.id || "empty";
  if (id === activityID) return;
  activityID = id;
  $("#recent").innerHTML =
    recent
      .map(
        (r) => `<article>
 <span class="badge ${r.suspicious ? "warn" : "accent"}">${r.suspicious ? "⚠ Suspicious" : esc(r.category)}</span>
 <div><strong>${esc(r.subject || "(No subject)")}</strong>
 <p>${esc(r.suspicious ? "Possible prompt injection. Extracted details suppressed." : r.summary)}</p>
 <div class="row">${r.labels.map((l) => `<span class="badge">${esc(l)}</span>`).join("")}</div></div>
 <small>${esc(stamp(r.created_at))}<br>${esc(providerName(r.provider))} · ${esc(r.model)} · ${r.latency_ms} ms</small>
 </article>`,
      )
      .join("") || '<p class="empty">Processed mail will appear here.</p>';
}

function invalidate() {
  revision++;
  $("#feedback").textContent = "";
  $("#pull").className = "";
  updateDirtyState();
}

function snapshot() {
  return JSON.stringify({
    provider: f.provider.value,
    endpoint: f.endpoint.value.trim(),
    model: f.model.value.trim(),
    fast: !!f.fast.checked,
    categories: categories.map((c) => ({
      name: (c.name || "").trim().toLowerCase(),
      description: (c.description || "").trim(),
    })),
  });
}

function updateDirtyState() {
  if (!savedSnapshot) return;
  $("#unsaved-hint").hidden = snapshot() === savedSnapshot;
}

function renderCategories() {
  const list = $("#cat-list");
  $("#cat-count").textContent = categories.length + " configured";
  list.innerHTML = "";
  categories.forEach((cat, idx) => {
    const row = document.createElement("div");
    row.className = "cat-row";
    const nameInput = document.createElement("input");
    nameInput.type = "text";
    nameInput.required = true;
    nameInput.spellcheck = false;
    nameInput.placeholder = "category_name";
    nameInput.maxLength = 40;
    nameInput.value = cat.name || "";
    nameInput.setAttribute("aria-label", "Category name");
    nameInput.oninput = () => {
      categories[idx].name = nameInput.value;
      updateDirtyState();
    };

    const descInput = document.createElement("input");
    descInput.type = "text";
    descInput.placeholder = "Description / hint for the AI (optional)";
    descInput.maxLength = 200;
    descInput.value = cat.description || "";
    descInput.setAttribute("aria-label", "Category description");
    descInput.oninput = () => {
      categories[idx].description = descInput.value;
      updateDirtyState();
    };

    const rm = document.createElement("button");
    rm.type = "button";
    rm.className = "cat-rm";
    rm.textContent = "×";
    rm.title = "Remove category";
    rm.setAttribute("aria-label", "Remove " + (cat.name || "category"));
    rm.disabled = categories.length <= 1;
    rm.onclick = () => {
      categories.splice(idx, 1);
      renderCategories();
      updateDirtyState();
    };

    row.append(nameInput, descInput, rm);
    list.append(row);
  });
}
function provider() {
  const cloud = f.provider.value === "openai";
  $("#cloud").hidden = !cloud;
  $("#local").hidden = $("#fetch").hidden = $("#pull").hidden = cloud;
  if (cloud) $("#pull-box").hidden = true;
  $("#models").hidden = true;
  f.consent.required = cloud;
  f.endpoint.readOnly = cloud;
  const draft = drafts[f.provider.value];
  f.endpoint.value = draft.endpoint;
  f.model.value = draft.model;
  f.key.disabled = state.key_managed || f.clear.checked;
  f.clear.disabled = state.key_managed;
  f.key.placeholder = state.key_managed
    ? "Managed by server"
    : state.key_configured
      ? "Saved · leave blank to keep"
      : "Enter API key";
  invalidate();
}
function initialize(c) {
  config.reset();
  drafts = {
    ollama: { endpoint: state.ollama_url, model: "qwen3.5:4b" },
    openai: { endpoint: state.openai_base_url, model: "" },
  };
  drafts[c.provider] = { endpoint: c.endpoint, model: c.model };
  f.provider.value = c.provider;
  f.fast.checked = !!c.disable_thinking;
  f.consent.checked = c.privacy_warning_acknowledged;
  categories = (
    Array.isArray(c.categories) && c.categories.length
      ? c.categories
      : DEFAULT_CATEGORIES
  ).map((cat) => ({ name: cat.name || "", description: cat.description || "" }));
  renderCategories();
  provider();
  savedSnapshot = snapshot();
  updateDirtyState();
  for (const el of [
    f.provider,
    $("#save"),
    $("#fetch"),
    $("#pull"),
    $("#probe"),
    $("#test button"),
    $("#cat-add"),
    $("#cat-reset"),
    $("#cat-save"),
  ])
    el.disabled = false;
}
config.oninput = ({ target }) => {
  invalidate();
  if (target === f.endpoint || target === f.model)
    drafts[f.provider.value][target.name] = target.value;
  if (target === f.endpoint) $("#models").hidden = true;
};
f.provider.onchange = () => {
  f.consent.checked = false;
  provider();
};
f.clear.onchange = () => {
  f.key.disabled = f.clear.checked || state.key_managed;
  if (f.clear.checked) f.key.value = "";
};

function payload() {
  const cloud = f.provider.value === "openai";
  const data = {
    provider: f.provider.value,
    endpoint: f.endpoint.value.trim(),
    model: f.model.value.trim(),
    disable_thinking: !cloud && f.fast.checked,
    privacy_warning_acknowledged: cloud && f.consent.checked,
    categories: categories.map((c) => ({
      name: (c.name || "").trim().toLowerCase().replace(/\s+/g, "_"),
      description: (c.description || "").trim(),
    })),
  };
  if (cloud && (f.key.value || f.clear.checked))
    data.api_key = f.clear.checked ? "" : f.key.value;
  return data;
}

async function saveAll(message) {
  if (!config.reportValidity() || !$("#categories").reportValidity()) return;
  const c = await api("config", "PUT", payload());
  f.key.value = "";
  status(await api("status"));
  initialize(c);
  notice(message);
}

config.onsubmit = run(() => saveAll("Settings saved"));
$("#categories").onsubmit = run(() => saveAll("Categories saved"));

$("#cat-add").onclick = () => {
  categories.push({ name: "", description: "" });
  renderCategories();
  updateDirtyState();
  const inputs = $("#cat-list").querySelectorAll(".cat-row input");
  if (inputs.length >= 2) inputs[inputs.length - 2].focus();
};

$("#cat-reset").onclick = () => {
  categories = DEFAULT_CATEGORIES.map((c) => ({ ...c }));
  renderCategories();
  updateDirtyState();
};

$("#fetch").onclick = run(async () => {
  if (!f.endpoint.reportValidity()) return;
  const el = $("#models"),
    endpoint = f.endpoint.value;
  el.hidden = false;
  el.textContent = "Checking Ollama…";
  $("#fetch").disabled = true;
  try {
    const { models } = await api("models?" + new URLSearchParams({ endpoint }));
    if (endpoint !== f.endpoint.value) return;
    el.textContent = models.length ? "" : "No models installed on this server.";
    for (const model of models) {
      const b = document.createElement("button");
      b.type = "button";
      b.textContent = model.name;
      const meta = document.createElement("small");
      meta.textContent = [
        model.family,
        model.parameter_size,
        model.size ? (model.size / 1e9).toFixed(1) + " GB" : "",
      ]
        .filter(Boolean)
        .join(" · ");
      b.append(meta);
      b.onclick = () => {
        drafts.ollama.model = f.model.value = model.name;
        invalidate();
        f.model.focus();
      };
      el.append(b);
    }
  } catch (e) {
    el.textContent = e.message;
  } finally {
    $("#fetch").disabled = false;
  }
});
function renderPull(p) {
  const box = $("#pull-box");
  if (!p || (!p.active && !p.done && !p.error && !p.status)) {
    box.hidden = true;
    return;
  }
  box.hidden = f.provider.value === "openai";
  const bar = $("#pull-bar");
  const cancelBtn = $("#pull-cancel");
  const text = $("#pull-text");
  cancelBtn.hidden = !p.active;
  $("#pull").disabled = !!p.active;
  if (p.active) {
    if (p.total > 0) {
      bar.value = p.percent || 0;
      text.textContent = `Pulling ${p.model} · ${p.status} (${fmtBytes(p.completed)} / ${fmtBytes(p.total)} · ${p.percent}%)`;
    } else {
      bar.removeAttribute("value");
      text.textContent = `Pulling ${p.model} · ${p.status || "starting…"}`;
    }
    text.className = "muted";
    wasPulling = true;
    clearTimeout(pullTimer);
    pullTimer = setTimeout(pollPull, 1000);
    return;
  }
  clearTimeout(pullTimer);
  if (p.done) {
    bar.value = 100;
    text.className = "accent";
    text.textContent = `Installed ${p.model} on Ollama.`;
    if (wasPulling) {
      wasPulling = false;
      notice(`Model ${p.model} downloaded`);
      $("#pull").className = "";
      if (!$("#models").hidden) $("#fetch").click();
      $("#probe").click();
    }
  } else if (p.error) {
    bar.value = 0;
    text.className = "danger";
    text.textContent = p.error;
    wasPulling = false;
  } else {
    bar.value = 0;
    text.className = "muted";
    text.textContent = p.status || "";
    wasPulling = false;
  }
}

async function pollPull() {
  try {
    renderPull(await api("models/pull"));
  } catch {
    clearTimeout(pullTimer);
  }
}

$("#pull").onclick = run(async () => {
  if (!f.endpoint.reportValidity() || !f.model.reportValidity()) return;
  const endpoint = f.endpoint.value.trim();
  const model = f.model.value.trim();
  $("#pull").disabled = true;
  try {
    const st = await api("models/pull", "POST", { endpoint, model });
    wasPulling = true;
    renderPull(st);
  } catch (e) {
    $("#pull").disabled = false;
    notice(e.message, true);
    pollPull();
  }
});

$("#pull-cancel").onclick = run(async () => {
  renderPull(await api("models/pull", "DELETE"));
});

$("#probe").onclick = run(async () => {
  if (!config.reportValidity()) return;
  const out = $("#feedback"),
    seq = revision;
  $("#probe").disabled = true;
  out.className = "muted";
  out.textContent = "Connecting…";
  try {
    const r = await api("test-connection", "POST", payload());
    if (seq !== revision) return;
    out.className = r.ok ? "accent" : "warn";
    out.textContent = r.message + " · " + r.latency_ms + " ms";
    $("#pull").className = r.model_installed === false ? "primary" : "";
  } catch (e) {
    if (seq === revision) {
      out.textContent = e.message;
      out.className = "danger";
    }
  } finally {
    $("#probe").disabled = false;
  }
});

$("#test").onsubmit = run(async () => {
  const out = $("#result");
  out.textContent = "Classifying…";
  try {
    const r = await api("classify", "POST", fields($("#test")));
    const x = r.extracted,
      a = x.appointment;
    const rows = [
      ["Category", r.category],
      ["Labels", r.labels?.join(", ")],
      ["Summary", r.summary],
      [
        "Carrier / tracking",
        [x.carrier, x.tracking_number].filter(Boolean).join(" · "),
      ],
      ["Invoice amount", x.invoice_amount],
      [
        "Appointment",
        a
          ? [a.title, stamp(a.start_iso) + " – " + stamp(a.end_iso), a.location]
              .filter(Boolean)
              .join(" · ")
          : null,
      ],
      [
        "Prompt injection",
        r.possible_prompt_injection ? "⚠ Possible attempt" : "Not detected",
      ],
      ["Latency", r.latency_ms + " ms"],
    ];
    out.innerHTML =
      "<dl>" +
      rows
        .map(
          ([k, v]) =>
            `<dt>${k}</dt><dd class="${k === "Prompt injection" && r.possible_prompt_injection ? "warn" : ""}">${esc(v == null || v === "" ? "—" : v)}</dd>`,
        )
        .join("") +
      "</dl>";
  } catch (e) {
    out.textContent = e.message;
  }
});

async function refresh() {
  try {
    if (!document.hidden) {
      status(await api("status"));
      if (!drafts) {
        initialize(await api("config"));
        pollPull();
      }
      activity(await api("activity"));
    }
  } catch (e) {
    $("#state").textContent = "Offline";
    $("#state").className = "badge warn";
    notice(e.message, true);
  } finally {
    setTimeout(refresh, 15000);
  }
}
refresh();
