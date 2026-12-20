import { $, api, esc, fields, notice, run, stamp } from "./skin.js";

const config = $("#config"),
  f = config.elements;
let state,
  drafts,
  revision = 0,
  activityID;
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
}
function provider() {
  const cloud = f.provider.value === "openai";
  $("#cloud").hidden = !cloud;
  $("#local").hidden = $("#fetch").hidden = cloud;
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
  provider();
  for (const el of [
    f.provider,
    $("#save"),
    $("#fetch"),
    $("#probe"),
    $("#test button"),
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
  };
  if (cloud && (f.key.value || f.clear.checked))
    data.api_key = f.clear.checked ? "" : f.key.value;
  return data;
}

config.onsubmit = run(async () => {
  const c = await api("config", "PUT", payload());
  f.key.value = "";
  status(await api("status"));
  initialize(c);
  notice("Settings saved");
});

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
      if (!drafts) initialize(await api("config"));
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
