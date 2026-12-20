import { $, api, run, notice, fields } from "./skin.js";
const form = $("form");
let version = 0;
async function refresh(path = "status", body) {
  const v = ++version;
  const { state, url } = await api(
    path,
    path === "status" ? "GET" : "POST",
    body,
  );
  if (version !== v) return;
  $("#state").textContent = state;
  $("#dot").dataset.state = state;
  $("#detail").textContent = {
    connected: "HomeCore is reachable on your private network.",
    standby: "Remote access is off.",
    connecting: "Waiting for the Tailscale node and TLS certificate…",
    error: "Connection failed. Check your key and tailnet HTTPS settings.",
  }[state];
  const busy = state === "connected" || state === "connecting";
  $("#disconnect").hidden = !busy;
  form.hidden = busy;
  $("#url").hidden = state !== "connected" || !url?.startsWith("https://");
  if (!$("#url").hidden) $("#link").href = $("#link").textContent = url;
}
form.onsubmit = run(async () => {
  await refresh("configure", fields(form));
  form.reset();
});
$("#refresh").onclick = run(() => refresh());
$("#disconnect").onclick = run(async () => {
  if (confirm("Disconnect this device? Remote sessions may close."))
    await refresh("disconnect");
});
$("#copy").onclick = run(async () => {
  await navigator.clipboard.writeText($("#link").href);
  notice("Address copied");
});
const poll = run(async () => {
  if (!document.hidden && !$("button:disabled")) await refresh();
});
poll();
setInterval(poll, 5000);
