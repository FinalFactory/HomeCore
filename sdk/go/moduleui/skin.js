const root = document.documentElement;
let applied = [];
window.addEventListener("message", (event) => {
  if (
    event.source !== window.parent ||
    event.origin !== window.location.origin ||
    event.data?.type !== "homecore:skin"
  )
    return;
  const { scheme, vars } = event.data;
  root.dataset.scheme = scheme === "light" ? "light" : "dark";
  root.style.colorScheme = root.dataset.scheme;
  for (const name of applied) root.style.removeProperty(name);
  applied = [];
  for (const [name, value] of Object.entries(vars || {})) {
    if (name.startsWith("--")) {
      root.style.setProperty(name, value);
      applied.push(name);
    }
  }
});
window.parent.postMessage(
  { type: "homecore:request-skin" },
  window.location.origin,
);

export const $ = (selector) => document.querySelector(selector);
export const settings =
  new URLSearchParams(location.search).get("view") === "settings";
export const esc = (value) =>
  String(value ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
export const fields = (form) => Object.fromEntries(new FormData(form));
export const stamp = (value) =>
  new Date(value).toLocaleString(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
  });
let timer;
export function notice(message, error = false) {
  const el = $("#notice");
  ($("dialog[open]") || document.body).prepend(el);
  el.hidden = false;
  el.classList.toggle("danger", error);
  el.textContent = message;
  clearTimeout(timer);
  timer = setTimeout(() => (el.hidden = true), error ? 9000 : 4000);
}
export function run(fn) {
  return async (event) => {
    event?.preventDefault();
    const button = event?.submitter;
    if (button) button.disabled = true;
    try {
      await fn(event);
    } catch (error) {
      notice(error.message, true);
    } finally {
      if (button) button.disabled = false;
    }
  };
}
export async function api(path, method = "GET", body) {
  const res = await fetch(new URL("../" + path, location.href), {
    method,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (res.status === 204) return;
  const text = await res.text();
  let data;
  try {
    data = JSON.parse(text);
  } catch {
    throw Error(text.slice(0, 200) || "Module unavailable");
  }
  if (!res.ok) throw Error(data.error || res.statusText);
  return data;
}
document.addEventListener("click", (event) =>
  event.target.closest("[data-close]")?.closest("dialog")?.close(),
);
