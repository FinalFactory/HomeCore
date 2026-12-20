import { $, esc, api, run, notice, stamp, fields, settings } from "./skin.js";
const send = $("#send"),
  account = $("#account"),
  providerDialog = $("#providerDialog"),
  providerForm = $("#providerForm"),
  reader = $("#reader"),
  folder = $("#folder"),
  search = $("[type=search]");
const SYNC_LABELS = {
  two_way: "Two-way sync",
  two_way_keep_archive: "Two-way (keep local archive)",
  pull_only: "Pull only",
  pull_and_delete: "Pull & delete on server",
};
const USER_MODE_LABELS = {
  email: "Full email",
  local_part: "Prefix before @",
  manual: "Custom username",
};
const PALETTE = [
  "#3b82f6",
  "#10b981",
  "#f59e0b",
  "#ec4899",
  "#8b5cf6",
  "#06b6d4",
  "#ef4444",
  "#84cc16",
];
let accounts = [],
  providers = [],
  editingProviderId = null,
  selectProviderAfterSave = false,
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

function selectedProvider() {
  return providers.find((p) => p.id === account.elements.provider_id.value);
}

function syncAccountProviderUI() {
  const p = selectedProvider();
  const summary = $("#providerSummary");
  const userRow = $("#usernameRow");
  const userInput = account.elements.username;
  if (!p) {
    summary.hidden = true;
    userRow.hidden = true;
    userInput.required = false;
    return;
  }
  const smtpMode = p.smtp_port === 587 ? "STARTTLS" : "TLS";
  summary.hidden = false;
  summary.innerHTML = `<strong>${esc(p.name)}</strong><span>IMAP ${esc(p.imap_host)}:${p.imap_port} (TLS) · SMTP ${esc(p.smtp_host)}:${p.smtp_port} (${smtpMode}) · ${esc(SYNC_LABELS[p.default_sync_mode] || p.default_sync_mode)}</span>${p.auth_hint ? `<small>${esc(p.auth_hint)}</small>` : ""}`;
  const manual = p.username_mode === "manual";
  userRow.hidden = !manual;
  userInput.required = manual;
  if (!manual) userInput.value = "";
}

function renderProviders(preferID) {
  if (!settings) return;
  const select = account.elements.provider_id;
  const current = preferID || select.value;
  select.replaceChildren(
    ...providers.map((p) => new Option(p.name, p.id)),
  );
  if (current && providers.some((p) => p.id === current)) {
    select.value = current;
  } else if (providers.length) {
    select.value = providers[0].id;
  }
  $("#providers").innerHTML =
    providers
      .map((p) => {
        const smtpMode = p.smtp_port === 587 ? "STARTTLS" : "TLS";
        const countLabel =
          p.account_count === 1 ? "1 account" : `${p.account_count} accounts`;
        return `<div class="provider-item">
 <div class="row between">
  <div class="row"><strong>${esc(p.name)}</strong>${p.builtin ? '<span class="badge accent">Built-in</span>' : ""}<span class="badge">${esc(countLabel)}</span></div>
  <div class="row"><button type="button" data-edit-provider="${esc(p.id)}">Edit</button>${p.builtin ? "" : `<button type="button" class="danger" data-delete-provider="${esc(p.id)}">Delete</button>`}</div>
 </div>
 <small>IMAP ${esc(p.imap_host)}:${p.imap_port} · SMTP ${esc(p.smtp_host)}:${p.smtp_port} (${smtpMode}) · ${esc(SYNC_LABELS[p.default_sync_mode] || p.default_sync_mode)} · Login: ${esc(USER_MODE_LABELS[p.username_mode] || p.username_mode)}</small>
 ${p.auth_hint ? `<small>${esc(p.auth_hint)}</small>` : ""}
</div>`;
      })
      .join("") ||
    '<p class="empty">Add your first mail provider above.</p>';
  syncAccountProviderUI();
}

function openProviderModal(p = null, autoSelect = false) {
  editingProviderId = p ? p.id : null;
  selectProviderAfterSave = autoSelect;
  providerForm.reset();
  const f = providerForm.elements;
  $("#providerDialogTitle").textContent = p
    ? `Edit provider · ${p.name}`
    : "Add mail provider";
  const note = $("#providerEditNote");
  const locked = Boolean(p?.builtin);
  f.name.disabled = locked;
  f.imap_host.disabled = locked;
  f.imap_port.disabled = locked;
  f.smtp_host.disabled = locked;
  f.smtp_port.disabled = locked;
  if (p) {
    f.name.value = p.name;
    f.imap_host.value = p.imap_host;
    f.imap_port.value = String(p.imap_port || 993);
    f.smtp_host.value = p.smtp_host;
    f.smtp_port.value = String(p.smtp_port || 465);
    f.default_sync_mode.value = p.default_sync_mode || "two_way";
    f.username_mode.value = p.username_mode || "email";
    f.auth_hint.value = p.auth_hint || "";
    if (locked) {
      note.hidden = false;
      note.textContent =
        "Built-in Gmail hosts and ports are fixed; you can customize the default sync mode and helper note.";
    } else if (p.account_count > 0) {
      note.hidden = false;
      note.textContent = `Saving updates server and sync settings for all ${p.account_count} linked account${p.account_count === 1 ? "" : "s"} and reconnects them.`;
    } else {
      note.hidden = true;
    }
  } else {
    f.imap_port.value = "993";
    f.smtp_port.value = "465";
    f.default_sync_mode.value = "two_way";
    f.username_mode.value = "email";
    note.hidden = true;
  }
  providerDialog.showModal();
  if (!locked) f.name.focus();
  else f.default_sync_mode.focus();
}

$("#newProviderBtn").onclick = () => openProviderModal(null, true);
$("#quickNewProvider").onclick = () => openProviderModal(null, true);
$("#providers").onclick = run(async (e) => {
  const editID = e.target.dataset.editProvider;
  if (editID) {
    const p = providers.find((item) => item.id === editID);
    if (p) openProviderModal(p, false);
    return;
  }
  const delID = e.target.dataset.deleteProvider;
  if (delID) {
    const p = providers.find((item) => item.id === delID);
    const msg =
      p && p.account_count > 0
        ? `Delete provider "${p.name}"? Its ${p.account_count} linked account${p.account_count === 1 ? "" : "s"} will keep their current server settings.`
        : `Delete provider "${p?.name || "this provider"}"?`;
    if (confirm(msg)) {
      await api("providers/" + encodeURIComponent(delID), "DELETE");
      notice("Provider deleted");
      await refresh();
    }
  }
});

providerForm.onsubmit = run(async () => {
  const f = providerForm.elements;
  const payload = {
    name: f.name.value,
    imap_host: f.imap_host.value,
    imap_port: Number(f.imap_port.value || 993),
    smtp_host: f.smtp_host.value,
    smtp_port: Number(f.smtp_port.value || 465),
    default_sync_mode: f.default_sync_mode.value,
    username_mode: f.username_mode.value,
    auth_hint: f.auth_hint.value,
  };
  let saved;
  if (editingProviderId) {
    saved = await api(
      "providers/" + encodeURIComponent(editingProviderId),
      "PUT",
      payload,
    );
    notice("Provider updated");
  } else {
    saved = await api("providers", "POST", payload);
    notice("Provider added");
  }
  providerDialog.close();
  await refresh(selectProviderAfterSave && saved?.id ? saved.id : undefined);
  if (selectProviderAfterSave) {
    account.elements.email_address.focus();
  }
});

function renderAccounts() {
  if (settings) {
    $("#accounts").innerHTML =
      accounts
        .map(
          (
            a,
          ) => `<section class="card stack"><div class="row between"><div class="row"><span class="color-dot" style="background:${esc(a.color || "#3b82f6")}"></span><h2>${esc(a.label)}</h2></div><span class="badge">${esc(a.provider)}</span></div><div>${esc(a.email_address)}<br><small>${esc(a.imap_host)}:${a.imap_port} · SMTP ${esc(a.smtp_host)}:${a.smtp_port} · ${esc(SYNC_LABELS[a.sync_mode] || a.sync_mode)} · Last sync · ${a.last_sync_at ? esc(stamp(a.last_sync_at)) : "Never"}</small></div>
 ${a.last_error ? `<p class="danger">${esc(a.last_error)}</p>` : ""}
 <div class="row"><button data-sync="${esc(a.id)}">Sync now</button><button class="danger" data-delete="${esc(a.id)}">Delete account</button></div></section>`,
        )
        .join("") || '<p class="empty">No accounts connected yet.</p>';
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
        `<button data-id="${esc(a.id)}" aria-pressed="${filter === a.id}"><span>${a.color ? `<span class="color-dot" style="background:${esc(a.color)};margin-right:6px"></span>` : ""}${esc(a.label)}</span><small>${a.unread_count || ""}</small></button>`,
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
account.elements.provider_id.onchange = syncAccountProviderUI;
account.onsubmit = run(async () => {
  const keepProvider = account.elements.provider_id.value;
  const data = fields(account);
  await api("accounts", "POST", data);
  account.reset();
  account.elements.provider_id.value = keepProvider;
  account.elements.color.value =
    PALETTE[(accounts.length + 1) % PALETTE.length];
  syncAccountProviderUI();
  notice("Account added");
  await refresh(keepProvider);
  account.elements.email_address.focus();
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
async function refresh(preferProviderID) {
  if (settings) {
    const [pData, aData] = await Promise.all([
      api("providers"),
      api("accounts"),
    ]);
    providers = pData.providers || [];
    accounts = aData.accounts || [];
    renderProviders(preferProviderID);
    renderAccounts();
    return;
  }
  accounts = (await api("accounts")).accounts;
  renderAccounts();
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
$("#refresh").onclick = run(() => refresh());
if (settings) {
  $("main").classList.add("narrow");
  $("#heading").textContent = "Mail providers & accounts";
  $("#settings").hidden = false;
} else $("#inbox").hidden = $("#compose").hidden = false;
run(() => refresh())();
