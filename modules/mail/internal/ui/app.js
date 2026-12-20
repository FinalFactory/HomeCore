import { $, esc, api, run, notice, stamp, fields, settings } from "./skin.js";
const send = $("#send"),
  account = $("#account"),
  reader = $("#reader"),
  folder = $("#folder"),
  search = $("[type=search]");
let accounts = [],
  filter = "",
  selected,
  version = 0,
  detailVersion = 0,
  replyTo = "",
  messages = [];
const path = (id) => "messages/" + encodeURIComponent(id);
const addresses = (s) =>
  s
    .split(",")
    .map((a) => a.trim())
    .filter(Boolean);
function compose(mode, m) {
  send.reset();
  const f = send.elements;
  $("#subjectTitle").textContent = mode;
  f.account_id.value = m?.account_id || filter || accounts[0].id;
  replyTo = m?.message_id_hdr || "";
  if (m) {
    const mine = new Set(accounts.map((a) => a.email_address.toLowerCase()));
    const sent = m.folder === "SENT";
    const to = sent ? m.to_addrs : [m.from_addr];
    f.to.value = to.join(", ");
    if (mode === "Reply all") {
      const others = [...m.to_addrs, ...m.cc_addrs].filter(
        (a) => !mine.has(a.toLowerCase()) && !to.includes(a),
      );
      f.cc.value = [...new Set(others)].join(", ");
    }
    f.subject.value = /^re:/i.test(m.subject) ? m.subject : "Re: " + m.subject;
  }
  $("#composer").showModal();
  if (m) f.body_plain.focus();
  else f.to.focus();
}
$("#compose").onclick = () => compose("New message");
send.onsubmit = run(async () => {
  const data = fields(send);
  for (const key of ["to", "cc", "bcc"]) data[key] = addresses(data[key]);
  await api("send", "POST", { ...data, in_reply_to: replyTo });
  $("#composer").close();
  notice("Message sent");
  await loadMessages();
});
function renderAccounts() {
  if (settings) {
    $("#accounts").innerHTML =
      accounts
        .map(
          (
            a,
          ) => `<section class="card stack"><div class="row between"><h2>${esc(a.label)}</h2><span class="badge">${esc(a.provider)}</span></div><div>${esc(a.email_address)}<br><small>Last sync · ${a.last_sync_at ? esc(stamp(a.last_sync_at)) : "Never"}</small></div>
 ${a.last_error ? `<p class="danger">${esc(a.last_error)}</p>` : ""}
 <div class="row"><button data-sync="${esc(a.id)}">Sync now</button><button class="danger" data-delete="${esc(a.id)}">Delete account</button></div></section>`,
        )
        .join("") || '<p class="empty">Add your first mailbox below.</p>';
    return;
  }
  const all = {
    id: "",
    label: "All accounts",
    unread_count: accounts.reduce((n, a) => n + a.unread_count, 0),
  };
  $("#filters").innerHTML = [all, ...accounts]
    .map(
      (a) =>
        `<button data-id="${esc(a.id)}" aria-pressed="${filter === a.id}"><span>${esc(a.label)}</span><small>${a.unread_count || ""}</small></button>`,
    )
    .join("");
  $("#compose").disabled = !accounts.length;
  send.elements.account_id.replaceChildren(
    ...accounts.map((a) => new Option(a.label + " · " + a.email_address, a.id)),
  );
}
$("#accounts").onclick = run(async (e) => {
  const { sync, delete: id } = e.target.dataset;
  if (sync) {
    await api("accounts/" + encodeURIComponent(sync) + "/sync", "POST");
    notice("Sync requested");
    setTimeout(run(refresh), 3000);
  }
  if (
    id &&
    confirm("Delete this account and all its locally stored messages?")
  ) {
    await api("accounts/" + encodeURIComponent(id), "DELETE");
    await refresh();
  }
});
function provider() {
  const gmail = account.elements.provider.value === "gmail";
  $("#custom").disabled = $("#custom").hidden = gmail;
  $("#gmail").hidden = !gmail;
}
account.elements.provider.onchange = provider;
account.onsubmit = run(async () => {
  const data = fields(account);
  if (data.smtp_port) data.smtp_port = Number(data.smtp_port);
  await api("accounts", "POST", data);
  account.reset();
  provider();
  notice("Account added");
  await refresh();
});
function clearReader() {
  detailVersion++;
  selected = null;
  reader.innerHTML = '<p class="empty">Select a message to read it here.</p>';
  $("#inbox").classList.remove("reading");
}
function rows() {
  $("#list").innerHTML =
    messages
      .map(
        (
          m,
        ) => `<button class="message ${m.is_read ? "" : "unread"}" data-id="${esc(m.id)}" aria-pressed="${m.id === selected?.id}">
 <div class="row between"><span>${esc(m.folder === "SENT" ? m.to_addrs.join(", ") : m.from_name || m.from_addr)}</span><small>${esc(new Date(m.received_at).toLocaleDateString())}</small></div>
 <span>${m.is_starred ? "★ " : ""}${m.possible_prompt_injection ? "⚠ " : ""}${esc(m.subject || "(No subject)")}</span>
 <small>${esc(m.snippet)}</small></button>`,
      )
      .join("") ||
    `<p class="empty">${accounts.length ? "No matching messages." : "Connect an account in Settings → Mail Hub."}</p>`;
  if (messages.length && messages.length % 50 === 0)
    $("#list").insertAdjacentHTML(
      "beforeend",
      '<button id="more">Load more</button>',
    );
}
async function loadMessages(append = false) {
  const seq = ++version;
  const query = new URLSearchParams({
    view: folder.value,
    q: search.value,
    account_id: filter,
    offset: append ? messages.length : 0,
  });
  const data = await api("messages?" + query);
  if (seq !== version) return;
  messages = append ? messages.concat(data.messages) : data.messages;
  rows();
  if (append && !data.messages.length) $("#more")?.remove();
}
function renderDetail(m) {
  const enrich = m.enrichment;
  reader.innerHTML = `<div class="stack"><div class="row"><button id="back">‹ Messages</button>
 <button data-flag="is_starred">${m.is_starred ? "★ Unstar" : "☆ Star"}</button>
 <button data-flag="is_archived">${m.is_archived ? "Move to inbox" : "Archive"}</button>
 <button data-flag="is_read">Mark ${m.is_read ? "unread" : "read"}</button></div>
 <h2>${esc(m.subject || "(No subject)")}</h2>
 <div><strong>${esc(m.from_name || m.from_addr)}</strong> <small>${esc(m.from_addr)} · ${esc(stamp(m.received_at))}</small><br>
 <small>To · ${esc(m.to_addrs.join(", "))}${m.cc_addrs.length ? " · Cc " + esc(m.cc_addrs.join(", ")) : ""}</small></div>
 <div class="row">${Object.entries(m.auth_results)
   .map(
     ([k, v]) =>
       `<span class="badge ${v === "pass" ? "accent" : v === "fail" ? "danger" : ""}">${esc(k.toUpperCase())} · ${esc(v || "unknown")}</span>`,
   )
   .join("")}</div>
 ${m.possible_prompt_injection ? '<strong class="warn">Possible prompt injection detected</strong>' : ""}
 ${enrich ? `<div class="insight"><strong>AI · ${esc(enrich.category)}</strong><p>${esc(enrich.summary)}</p><small>${esc(enrich.provider)} · ${esc(enrich.model)}</small></div>` : ""}
 <pre>${esc(m.body_plain || m.snippet || "No plain text available.")}</pre>
 <div class="row"><button class="primary" id="reply">Reply</button><button id="all">Reply all</button></div></div>`;
  $("#back").onclick = () => {
    clearReader();
    rows();
  };
  $("#reply").onclick = () => compose("Reply", m);
  $("#all").onclick = () => compose("Reply all", m);
  for (const b of reader.querySelectorAll("[data-flag]"))
    b.onclick = run(async () => {
      const key = b.dataset.flag;
      const value = !m[key];
      await api(path(m.id), "PATCH", { [key]: value });
      m[key] = value;
      if (selected === m) {
        if (
          key === "is_archived" ||
          (key === "is_starred" && folder.value === "starred")
        )
          clearReader();
        else renderDetail(m);
      }
      await refresh();
    });
}
$("#list").onclick = run(async (e) => {
  if (e.target.id === "more") return loadMessages(true);
  const id = e.target.closest("[data-id]")?.dataset.id;
  if (!id) return;
  const seq = ++detailVersion;
  const m = await api(path(id));
  if (seq !== detailVersion) return;
  selected = m;
  renderDetail(m);
  $("#inbox").classList.add("reading");
  reader.scrollTop = 0;
  rows();
});
$("#filters").onclick = run(async (e) => {
  const b = e.target.closest("button");
  if (!b) return;
  filter = b.dataset.id;
  clearReader();
  renderAccounts();
  await loadMessages();
});
let debounce;
search.oninput = () => {
  clearTimeout(debounce);
  debounce = setTimeout(
    run(() => {
      clearReader();
      return loadMessages();
    }),
    220,
  );
};
folder.onchange = run(() => {
  clearReader();
  return loadMessages();
});
async function refresh() {
  accounts = (await api("accounts")).accounts;
  renderAccounts();
  if (!settings) {
    await loadMessages();
    const deepItem = new URLSearchParams(location.search).get("item");
    if (deepItem && !selected) {
      const m = await api(path(deepItem));
      selected = m;
      renderDetail(m);
      $("#inbox").classList.add("reading");
      rows();
    }
  }
}
$("#refresh").onclick = run(refresh);
if (settings) {
  $("main").classList.add("narrow");
  $("#heading").textContent = "Mail accounts";
  $("#settings").hidden = false;
} else $("#inbox").hidden = $("#compose").hidden = false;
run(refresh)();
