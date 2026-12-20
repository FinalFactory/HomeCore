import { $, api, run, notice, fields } from "./skin.js";
const config = $("#config"),
  f = config.elements;
let status;
function provider() {
  const cloud = f.provider.value === "openai";
  $("#cloud").hidden = !cloud;
  f.consent.required = cloud;
  const url = cloud ? status.openai_base_url : status.ollama_url;
  f.endpoint.replaceChildren(new Option(url, url));
  f.key.disabled = status.key_managed;
  f.clear.disabled = status.key_managed;
  f.key.placeholder = status.key_managed
    ? "Managed by server"
    : status.key_configured
      ? "Saved · leave blank to keep"
      : "Enter API key";
}
async function load() {
  const [c, state] = await Promise.all([api("config"), api("status")]);
  status = state;
  $("#state").textContent =
    (state.consumer_ready ? "Listening" : "Waiting for stream") +
    " · " +
    state.processed +
    " processed · " +
    state.retries +
    " retries";
  config.reset();
  f.provider.value = c.provider;
  f.model.value = c.model;
  f.consent.checked = c.privacy_warning_acknowledged;
  provider();
  $("#active").textContent = c.provider + " · " + c.model;
  $("#config button").disabled = $("#test button").disabled = false;
}
f.provider.onchange = () => {
  f.consent.checked = false;
  provider();
};
config.onsubmit = run(async () => {
  const data = {
    provider: f.provider.value,
    endpoint: f.endpoint.value,
    model: f.model.value.trim(),
    privacy_warning_acknowledged:
      f.provider.value === "openai" && f.consent.checked,
  };
  if (data.provider === "openai" && (f.key.value || f.clear.checked))
    data.api_key = f.clear.checked ? "" : f.key.value;
  await api("config", "PUT", data);
  notice("Settings saved");
  await load();
});
$("#test").onsubmit = run(async () => {
  const out = $("#result");
  out.textContent = "Classifying…";
  try {
    const r = await api("classify", "POST", fields($("#test")));
    out.textContent = [
      r.possible_prompt_injection ? "Warning · possible prompt injection" : "",
      r.category,
      ...r.labels,
      r.summary,
    ]
      .filter(Boolean)
      .join("\n");
  } catch (error) {
    out.textContent = error.message;
  }
});
run(load)();
