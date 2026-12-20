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

const composer = $("#composer");
const maxBytes = 10 * 1024 * 1024;
const color = (value) => (/^#[0-9a-f]{6}$/i.test(value) ? value : PALETTE[0]);
function size(n) {
  if (n < 1024) return n + " B";
  return n < 1048576
    ? (n / 1024).toFixed(1) + " KB"
    : (n / 1048576).toFixed(2) + " MB";
}
let files = [];
const totalSize = (list) => list.reduce((total, file) => total + file.size, 0);

function renderFiles() {
  $("#outgoingFiles").innerHTML = files
    .map(
      (file, i) =>
        `<button type="button" class="chip" data-remove="${i}" aria-label="Remove ${esc(file.name)}">${esc(file.name)} · ${size(file.size)} ×</button>`,
    )
    .join("");
  $("#fileLimit").textContent = files.length
    ? size(totalSize(files)) + " of 10 MB"
    : "10 MB total";
}
$("#attach").onclick = () => $("#files").click();
$("#files").onchange = ({ target }) => {
  const next = files.concat([...target.files]);
  target.value = "";
  if (totalSize(next) > maxBytes)
    return notice("Attachments exceed 10 MB in total.", true);
  files = next;
  renderFiles();
};
$("#outgoingFiles").onclick = (e) => {
  const index = e.target.closest("[data-remove]")?.dataset.remove;
  if (index === undefined) return;
  files.splice(Number(index), 1);
  renderFiles();
};
function readFile(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = reader.onabort = () =>
      reject(Error("Could not read " + file.name));
    reader.onload = () =>
      resolve({
        filename: file.name,
        content_type: file.type || "application/octet-stream",
        data_base64: reader.result.split(",")[1],
      });
    reader.readAsDataURL(file);
  });
}

function compose(mode, m) {
  if (!accounts.length) return;
  send.reset();
  files = [];
  renderFiles();
  const f = send.elements;
  $("#subjectTitle").textContent = mode;
  f.account_id.value = m?.account_id || filter || accounts[0].id;
  replyTo = "";
  const forward = mode === "Forward";
  if (m) {
    const from = m.from_name
      ? m.from_name + " <" + m.from_addr + ">"
      : m.from_addr;
    const date = stamp(m.received_at);
    const quoted = (m.body_plain || m.snippet || "").replace(/^/gm, "> ");
    if (forward) {
      f.subject.value = "Fwd: " + m.subject;
      f.body_plain.value = `\n\n---------- Forwarded message ----------\nFrom: ${from}\nDate: ${date}\nSubject: ${m.subject}\nTo: ${m.to_addrs.join(", ")}\n\n${quoted}`;
    } else {
      const id = m.message_id_hdr?.trim().replace(/^<|>$/g, "");
      if (id && !/[<>\s]/.test(id)) replyTo = "<" + id + ">";
      const to = m.folder === "SENT" ? m.to_addrs : [m.from_addr];
      f.to.value = to.join(", ");
      if (mode === "Reply all") {
        const seen = new Set(
          [...accounts.map((a) => a.email_address), ...to].map((v) =>
            v.toLowerCase(),
          ),
        );
        f.cc.value = [...m.to_addrs, ...m.cc_addrs]
          .filter((a) => {
            const key = a.toLowerCase();
            if (seen.has(key)) return false;
            seen.add(key);
            return true;
          })
          .join(", ");
      }
      f.subject.value = /^re:/i.test(m.subject)
        ? m.subject
        : "Re: " + m.subject;
      f.body_plain.value = `\n\nOn ${date}, ${from} wrote:\n${quoted}`;
    }
  }
  $("#copies").open = !!f.cc.value;
  composer.showModal();
  f.body_plain.setSelectionRange(0, 0);
  (m && !forward ? f.body_plain : f.to).focus();
}
$("#compose").onclick = () => compose("New message");
let sending = false;
composer.oncancel = (e) => {
  if (sending) e.preventDefault();
};
composer.onclose = () => {
  files = [];
  send.reset();
  renderFiles();
};
send.onsubmit = run(async () => {
  if (sending) return;
  const data = fields(send);
  for (const key of ["to", "cc", "bcc"]) data[key] = addresses(data[key]);
  sending = true;
  send.inert = true;
  try {
    const attachments = await Promise.all(files.map(readFile));
    await api("send", "POST", { ...data, in_reply_to: replyTo, attachments });
    composer.close();
    notice("Message sent");
    await loadMessages();
  } finally {
    sending = false;
    send.inert = false;
  }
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
  select.replaceChildren(...providers.map((p) => new Option(p.name, p.id)));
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
      .join("") || '<p class="empty">Add your first mail provider above.</p>';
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
          ) => `<section class="card stack"><div class="row between"><div class="row"><span class="color-dot" style="background:${color(a.color)}"></span><h2>${esc(a.label)}</h2></div><span class="badge">${esc(a.provider)}</span></div><div>${esc(a.email_address)}<br><small>${esc(a.imap_host)}:${a.imap_port} · SMTP ${esc(a.smtp_host)}:${a.smtp_port} · ${esc(SYNC_LABELS[a.sync_mode] || a.sync_mode)} · Last sync · ${a.last_sync_at ? esc(stamp(a.last_sync_at)) : "Never"}</small></div>
 ${a.last_error ? `<p class="danger">${esc(a.last_error)}</p>` : ""}
 <div class="row"><button data-edit-account="${esc(a.id)}">Edit</button><button data-sync="${esc(a.id)}">Sync now</button><button class="danger" data-delete="${esc(a.id)}">Delete account</button></div></section>`,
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
        `<button data-id="${esc(a.id)}" aria-pressed="${filter === a.id}"><span>${a.color ? `<span class="color-dot" style="background:${color(a.color)};margin-right:6px"></span>` : ""}${esc(a.label)}</span><small>${a.unread_count || ""}</small></button>`,
    )
    .join("");
  $("#compose").disabled = !accounts.length;
  if (composer.open) return;
  send.elements.account_id.replaceChildren(
    ...accounts.map((a) => new Option(a.label + " · " + a.email_address, a.id)),
  );
}
$("#accounts").onclick = run(async (e) => {
  const { sync, editAccount, delete: id } = e.target.dataset;
  if (editAccount)
    return editConnection(accounts.find((a) => a.id === editAccount));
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

// Connected accounts
const editForm = $("#accountForm");
function editConnection(a) {
  const f = editForm.elements;
  editForm.reset();
  editForm.dataset.id = a.id;
  $("#accountAddress").textContent = a.email_address;
  f.label.value = a.label;
  f.color.value = color(a.color);
  f.sync_mode.replaceChildren(
    ...Object.entries(SYNC_LABELS).map(([v, label]) => new Option(label, v)),
  );
  f.sync_mode.value = a.sync_mode;
  f.provider_id.replaceChildren(
    ...providers.map((p) => new Option(p.name, p.id)),
  );
  if (!a.provider_id)
    f.provider_id.add(new Option("Keep current servers", ""), 0);
  f.provider_id.value = a.provider_id || "";
  function preview() {
    const provider = providers.find((p) => p.id === f.provider_id.value);
    const servers = provider || a;
    const manual = provider?.username_mode === "manual";
    f.username.disabled = !manual;
    f.username.required = manual;
    $("#editUsername").hidden = !manual;
    f.username.value = provider?.id === a.provider_id ? a.username : "";
    $("#serverPreview").textContent =
      `IMAP ${servers.imap_host}:${servers.imap_port} · SMTP ${servers.smtp_host}:${servers.smtp_port}${provider?.auth_hint ? " · " + provider.auth_hint : ""}`;
  }
  f.provider_id.onchange = () => {
    preview();
    f.sync_mode.value =
      providers.find((p) => p.id === f.provider_id.value)?.default_sync_mode ||
      a.sync_mode;
  };
  preview();
  $("#editAccount").showModal();
}
$("#editAccount").onclose = () => editForm.reset();
editForm.onsubmit = run(async () => {
  const data = fields(editForm);
  if (!data.provider_id) delete data.provider_id;
  await api("accounts/" + encodeURIComponent(editForm.dataset.id), "PUT", data);
  $("#editAccount").close();
  notice("Account updated");
  await refresh();
});
$("#syncAll").onclick = run(async () => {
  const button = $("#syncAll");
  button.disabled = true;
  try {
    const { syncing } = await api("sync-all", "POST");
    notice(`Sync requested for ${syncing} account${syncing === 1 ? "" : "s"}`);
    setTimeout(run(refresh), 3000);
  } finally {
    button.disabled = false;
  }
});

// Tier-1 automation
const ruleForm = $("#ruleForm");
const conditions = $("#conditions");
const actions = {
  mark_read: "Mark read",
  star: "Star",
  archive: "Archive",
  notify_high: "High priority notification",
  suppress_push: "Suppress push notifications",
};
const conditionFields = {
  account: "Account email",
  from: "From",
  to: "To",
  subject: "Subject",
  body: "Body",
  has_attachment: "Has attachment",
};
const operators = {
  contains: "contains",
  equals: "equals",
  regex: "matches regex",
};
let rules = [];
function showRules(active) {
  $("#connections").hidden = active;
  $("#automation").hidden = !active;
  $("#accountsTab").setAttribute("aria-pressed", String(!active));
  $("#rulesTab").setAttribute("aria-pressed", String(active));
}
$("#accountsTab").onclick = () => showRules(false);
$("#rulesTab").onclick = () => showRules(true);
$("#actions").innerHTML = Object.entries(actions)
  .map(
    ([key, label]) =>
      `<label class="row"><input type="checkbox" name="${key}">${label}</label>`,
  )
  .join("");
const rulePath = (id) => "rules/" + encodeURIComponent(id);
async function loadRules() {
  rules = (await api("rules")).rules;
  $("#rules").innerHTML =
    rules
      .map((r) => {
        const summary = [
          ...(r.actions.add_labels || []).map((label) => "Label · " + label),
          ...Object.keys(actions)
            .filter((k) => r.actions[k])
            .map((k) => actions[k]),
        ];
        return `<section class="card stack" data-rule="${esc(r.id)}">
      <div class="row between"><div class="row"><span class="badge">Priority ${r.priority}</span><h3>${esc(r.name)}</h3></div>
      <label class="row"><input type="checkbox" role="switch" aria-label="Enable ${esc(r.name)}" ${r.enabled ? "checked" : ""}>${r.enabled ? "Enabled" : "Disabled"}</label></div>
      <small>Match ${esc(r.match_mode)} · ${r.conditions.length} condition${r.conditions.length === 1 ? "" : "s"} → ${esc(summary.join(", ") || "No actions")}</small>
      <div class="row"><button data-edit>Edit</button><button class="danger" data-delete>Delete</button></div>
    </section>`;
      })
      .join("") ||
    '<p class="empty">Create a rule to organize new mail automatically.</p>';
}
$("#rules").onchange = run(async ({ target }) => {
  const id = target.closest("[data-rule]").dataset.rule;
  target.disabled = true;
  try {
    await api(rulePath(id), "PUT", { enabled: target.checked });
  } catch (error) {
    target.checked = !target.checked;
    throw error;
  } finally {
    target.disabled = false;
  }
  await loadRules();
});
$("#rules").onclick = async (e) => {
  const btn = e.target.closest("button");
  if (!btn) return;
  const r = rules.find(
    (rule) => rule.id === btn.closest("[data-rule]").dataset.rule,
  );
  if (btn.hasAttribute("data-edit")) return editRule(r);
  if (confirm('Delete rule "' + r.name + '"?'))
    await run(async () => {
      await api(rulePath(r.id), "DELETE");
      await loadRules();
    })();
};

function addCondition(
  c = { field: "subject", operator: "contains", value: "" },
) {
  const row = document.createElement("div");
  row.className = "condition";
  row.innerHTML = `<select aria-label="Condition field"></select><select aria-label="Operator"></select>
  <input aria-label="Condition value" placeholder="Value" required><button type="button" aria-label="Remove condition">×</button>`;
  const [field, operator, value, remove] = row.children;
  field.replaceChildren(
    ...Object.entries(conditionFields).map(
      ([k, label]) => new Option(label, k),
    ),
  );
  field.value = c.field;
  function update() {
    const flag = field.value === "has_attachment";
    const previous = operator.value;
    operator.replaceChildren(
      ...(flag
        ? [new Option("is true", "true"), new Option("is false", "false")]
        : Object.entries(operators).map(([k, label]) => new Option(label, k))),
    );
    if (!flag && previous in operators) operator.value = previous;
    value.hidden = value.disabled = flag;
    row.classList.toggle("boolean", flag);
  }
  field.onchange = update;
  update();
  if (c.field === "has_attachment")
    operator.value = c.value === "false" ? "false" : "true";
  else {
    operator.value = c.operator;
    value.value = c.value;
  }
  remove.onclick = () => {
    if (conditions.children.length === 1)
      return notice("Keep at least one condition.", true);
    row.remove();
  };
  conditions.append(row);
}
function editRule(r) {
  ruleForm.reset();
  ruleForm.dataset.id = r?.id || "";
  $("#ruleTitle").textContent = r ? "Edit rule" : "New rule";
  conditions.replaceChildren();
  if (r) {
    const f = ruleForm.elements;
    f.name.value = r.name;
    f.priority.value = r.priority;
    f.enabled.checked = r.enabled;
    f.match_mode.value = r.match_mode;
    f.add_labels.value = (r.actions.add_labels || []).join(", ");
    for (const key of Object.keys(actions)) f[key].checked = !!r.actions[key];
    r.conditions.forEach(addCondition);
  } else addCondition();
  $("#ruleDialog").showModal();
}
$("#newRule").onclick = () => editRule();
$("#addCondition").onclick = () => addCondition();
ruleForm.onsubmit = run(async () => {
  const f = ruleForm.elements,
    id = ruleForm.dataset.id;
  const result = { add_labels: [...new Set(addresses(f.add_labels.value))] };
  for (const key of Object.keys(actions)) result[key] = f[key].checked;
  if (
    !result.add_labels.length &&
    !Object.keys(actions).some((key) => result[key])
  )
    throw Error("Choose at least one action.");
  const payload = {
    name: f.name.value.trim(),
    priority: f.priority.valueAsNumber,
    enabled: f.enabled.checked,
    match_mode: f.match_mode.value,
    actions: result,
    conditions: [...conditions.children].map((row) => {
      const [field, op, value] = row.children;
      const flag = field.value === "has_attachment";
      return {
        field: field.value,
        operator: flag ? "is_true" : op.value,
        value: flag ? op.value : value.value,
      };
    }),
  };
  await api(id ? rulePath(id) : "rules", id ? "PUT" : "POST", payload);
  $("#ruleDialog").close();
  notice("Rule saved");
  await loadRules();
});

function clearReader() {
  detailVersion++;
  opening = null;
  selected = null;
  reader.innerHTML = '<p class="empty">Select a message to read it here.</p>';
  $("#inbox").classList.remove("reading");
}

function highlight(text) {
  const q = search.value.trim();
  if (!q || !text) return esc(text);
  const pattern = new RegExp(q.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi");
  let result = "",
    offset = 0,
    count = 0;
  for (const match of text.matchAll(pattern)) {
    result +=
      esc(text.slice(offset, match.index)) +
      "<mark>" +
      esc(match[0]) +
      "</mark>";
    offset = match.index + match[0].length;
    if (++count === 1000) break;
  }
  return result + esc(text.slice(offset));
}
function rows() {
  $("#list").innerHTML =
    messages
      .map((m) => {
        const sender =
          m.folder === "SENT"
            ? m.to_addrs.join(", ")
            : m.from_name || m.from_addr;
        const showAddress =
          m.from_name &&
          m.folder !== "SENT" &&
          search.value.trim() &&
          m.from_addr.toLowerCase().includes(search.value.trim().toLowerCase());
        return `<button class="message ${m.is_read ? "" : "unread"}" data-id="${esc(m.id)}" aria-pressed="${m.id === selected?.id}">
      <div class="row between"><span>${highlight(sender)}${showAddress ? " · " + highlight(m.from_addr) : ""}</span><small>${esc(new Date(m.received_at).toLocaleDateString())}</small></div>
      <span>${m.is_starred ? "★ " : ""}${m.possible_prompt_injection ? "⚠ " : ""}${m.has_attachments ? "📎 " : ""}${highlight(m.subject || "(No subject)")}</span>
      <small>${highlight(m.snippet)}</small>
      ${m.folder !== "SENT" ? `<span class="account-pill badge" style="--account:${color(m.account_color)}">To: ${esc(m.account_email)}</span>` : ""}
    </button>`;
      })
      .join("") ||
    `<p class="empty">${accounts.length ? "No matching messages." : "Connect an account in Settings → Mail Hub."}</p>`;
  if (hasMore)
    $("#list").insertAdjacentHTML(
      "beforeend",
      '<button id="more">Load more</button>',
    );
}

let hasMore = false;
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
  hasMore = data.messages.length === 50;
  rows();
}

function insight(m) {
  const e = m.enrichment;
  const warning =
    m.possible_prompt_injection || e?.possible_prompt_injection
      ? '<div class="warning" role="alert"><strong>⚠ Possible prompt injection detected</strong><p>Verify the sender and content before following instructions or using extracted details.</p></div>'
      : "";
  if (!e) return warning;
  const x = e.extracted || {},
    appointment = x.appointment;
  const time = (iso) =>
    iso && Number.isFinite(Date.parse(iso)) ? stamp(iso) : "";
  return (
    warning +
    `<section class="insight stack">
    <div class="row"><strong>AI insight</strong>${e.category ? `<span class="badge">${esc(e.category)}</span>` : ""}</div>
    ${e.summary ? `<p>${esc(e.summary)}</p>` : ""}
    ${e.labels?.length ? `<div class="row">${e.labels.map((label) => `<span class="badge">${esc(label)}</span>`).join("")}</div>` : ""}
    ${
      x.carrier || x.tracking_number
        ? `<div class="row"><b>${esc(x.carrier || "Tracking")}</b>
      ${x.tracking_number ? `<code>${esc(x.tracking_number)}</code><button id="copyTracking">Copy</button>` : ""}</div>`
        : ""
    }
    ${x.invoice_amount != null ? `<div>Invoice amount · <b>${esc(x.invoice_amount)}</b></div>` : ""}
    ${appointment ? `<div><b>${esc(appointment.title || "Appointment")}</b><br>${esc([time(appointment.start_iso), time(appointment.end_iso)].filter(Boolean).join(" – "))}${appointment.location ? "<br>" + esc(appointment.location) : ""}</div>` : ""}
    <small>${esc([e.provider, e.model].filter(Boolean).join(" · "))}</small>
  </section>`
  );
}

function renderHTML() {
  const frame = $("#mailHTML");
  if (!frame || frame.hidden) return;
  // IMAP ingestion sanitizes markup. Apply a second boundary even for legacy mail.
  const template = document.createElement("template");
  template.innerHTML = selected.body_html;
  template.content
    .querySelectorAll("meta,base,link,script,iframe,object,embed,form")
    .forEach((el) => el.remove());
  template.content
    .querySelectorAll("[href]")
    .forEach((el) => el.removeAttribute("href"));
  const scheme =
    document.documentElement.dataset.scheme === "light" ? "light" : "dark";
  const style = getComputedStyle(reader);
  frame.srcdoc = `<!doctype html><html><head><meta charset="utf-8">
    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'">
    <style>
      :root{color-scheme:${scheme}}
      body{margin:0;color:${style.color};background:transparent;font:15px/1.6 system-ui,sans-serif;overflow-wrap:anywhere}
      img,table{max-width:100%}img{height:auto}pre{white-space:pre-wrap}blockquote{margin-inline:8px;padding-inline:12px;border-left:2px solid currentColor}
    </style></head><body>${template.innerHTML}</body></html>`;
}
new MutationObserver(renderHTML).observe(document.documentElement, {
  attributes: true,
  attributeFilter: ["data-scheme", "style"],
});
function showHTML(html) {
  $("#plain").hidden = html;
  $("#mailHTML").hidden = !html;
  $("#htmlButton").setAttribute("aria-pressed", String(html));
  $("#plainButton").setAttribute("aria-pressed", String(!html));
  if (html) renderHTML();
}
function renderDetail(m, html = !!m.body_html?.trim()) {
  reader.innerHTML = `<div class="stack">
    <div class="row toolbar">
      <button id="back">‹ Messages</button>
      <button data-flag="is_starred">${m.is_starred ? "★ Unstar" : "☆ Star"}</button>
      <button data-flag="is_archived">${m.is_archived ? "Unarchive" : "Archive"}</button>
      <button data-flag="is_read" ${pendingRead.has(m.id) ? "disabled" : ""}>Mark ${m.is_read ? "unread" : "read"}</button>
      <button data-flag="is_deleted">${m.is_deleted ? "Restore from Trash" : "Move to Trash"}</button>
      ${m.is_deleted ? '<button class="danger" id="purge">Delete permanently</button>' : ""}
    </div>
    <h2>${highlight(m.subject || "(No subject)")}</h2>
    <div><strong>${highlight(m.from_name || m.from_addr)}</strong> <small>${m.from_name ? highlight(m.from_addr) + " · " : ""}${esc(stamp(m.received_at))}</small><br>
    <small>To: ${esc(m.to_addrs.join(", "))}${m.cc_addrs.length ? " · Cc: " + esc(m.cc_addrs.join(", ")) : ""}${m.bcc_addrs?.length ? " · Bcc: " + esc(m.bcc_addrs.join(", ")) : ""}</small></div>
    <div class="row">${Object.entries(m.auth_results)
      .map(
        ([k, v]) =>
          `<span class="badge ${v === "pass" ? "accent" : v === "fail" ? "danger" : ""}">${esc(k.toUpperCase())} · ${esc(v || "unknown")}</span>`,
      )
      .join("")}</div>
    <form id="labels" class="row">
      ${m.labels.map((label, i) => `<button type="button" class="chip" data-label="${i}" aria-label="Remove label ${esc(label)}">${esc(label)} ×</button>`).join("")}
      <input placeholder="New label" aria-label="New label" required maxlength="80" name="label"><button>Add label</button>
    </form>
    ${insight(m)}
    ${m.attachments?.length ? `<div class="row">${m.attachments.map((a) => `<a class="chip" download href="../${path(m.id)}/attachments/${encodeURIComponent(a.id)}">↓ ${esc(a.filename)} · ${size(a.size_bytes)}</a>`).join("")}</div>` : ""}
    <div class="row between">
      <div class="row"><button id="reply" class="primary">Reply</button><button id="all">Reply all</button><button id="forward">Forward</button></div>
      ${m.body_html?.trim() ? '<div class="row"><button id="htmlButton">HTML</button><button id="plainButton">Plain text</button></div>' : ""}
    </div>
    <pre id="plain">${highlight(m.body_plain || m.snippet || "No plain text available.")}</pre>
    <iframe id="mailHTML" title="HTML message" sandbox="" referrerpolicy="no-referrer" hidden></iframe>
  </div>`;
  if ($("#htmlButton")) {
    showHTML(html);
    $("#htmlButton").onclick = () => showHTML(true);
    $("#plainButton").onclick = () => showHTML(false);
  }
  if ($("#copyTracking"))
    $("#copyTracking").onclick = run(async () => {
      if (!navigator.clipboard)
        throw Error(
          "Clipboard unavailable. Select the tracking number to copy it.",
        );
      await navigator.clipboard.writeText(
        m.enrichment.extracted.tracking_number,
      );
      notice("Tracking number copied");
    });
  $("#back").onclick = closeReader;
  $("#reply").onclick = () => compose("Reply", m);
  $("#all").onclick = () => compose("Reply all", m);
  $("#forward").onclick = () => compose("Forward", m);
  $("#labels").onsubmit = run(async () => {
    const label = $("#labels").elements.label.value.trim();
    if (label && !m.labels.includes(label))
      await updateMessage(m, { labels: [...m.labels, label] });
  });
  for (const b of reader.querySelectorAll("[data-label]"))
    b.onclick = run(() =>
      updateMessage(m, {
        labels: m.labels.filter((_, i) => i !== Number(b.dataset.label)),
      }),
    );
  for (const b of reader.querySelectorAll("[data-flag]")) {
    const key = b.dataset.flag;
    b.onclick = run(() => updateMessage(m, { [key]: !m[key] }));
  }
  if ($("#purge"))
    $("#purge").onclick = run(async () => {
      if (
        !confirm(
          "Permanently delete this local message and its attachments? This cannot be undone.",
        )
      )
        return;
      await api(path(m.id), "DELETE");
      if (selected === m) closeReader();
      await refresh();
    });
}

function closeReader() {
  clearReader();
  rows();
}
async function updateMessage(m, patch) {
  await api(path(m.id), "PATCH", patch);
  Object.assign(m, patch);
  const row = messages.find((item) => item.id === m.id);
  if (row) Object.assign(row, patch);
  const leavesView =
    "is_deleted" in patch ||
    "is_archived" in patch ||
    (folder.value === "starred" && patch.is_starred === false);
  if (selected === m) {
    if (leavesView || patch.is_read === false) closeReader();
    else renderDetail(m, !$("#mailHTML").hidden);
  }
  if (leavesView || "is_read" in patch) await refresh();
  else rows();
}
const pendingRead = new Set();
let opening;
async function openMessage(id) {
  const seq = ++detailVersion;
  opening = id;
  let m;
  try {
    m = await api(path(id));
  } finally {
    if (seq === detailVersion) opening = null;
  }
  if (seq !== detailVersion) return;
  selected = m;
  const markRead = !m.is_read && !pendingRead.has(id);
  if (markRead) {
    pendingRead.add(id);
    const row = messages.find((item) => item.id === id);
    const a = accounts.find((a) => a.id === m.account_id);
    if (
      a &&
      m.folder === "INBOX" &&
      !m.is_archived &&
      !m.is_deleted &&
      (!row || !row.is_read)
    ) {
      a.unread_count = Math.max(0, a.unread_count - 1);
      renderAccounts();
    }
    if (row) row.is_read = true;
  }
  if (pendingRead.has(id)) m.is_read = true;
  renderDetail(m);
  $("#inbox").classList.add("reading");
  reader.scrollTop = 0;
  rows();
  $('#list [aria-pressed="true"]')?.scrollIntoView({ block: "nearest" });
  if (!markRead) return;
  try {
    await api(path(id), "PATCH", { is_read: true });
  } catch (error) {
    if (selected?.id === id) {
      selected.is_read = false;
      renderDetail(selected, !$("#mailHTML").hidden);
    }
    await refresh();
    throw error;
  } finally {
    pendingRead.delete(id);
    if (selected?.id === id) $('[data-flag="is_read"]').disabled = false;
  }
}
$("#list").onclick = run(async (e) => {
  if (e.target.id === "more") return loadMessages(true);
  const id = e.target.closest("[data-id]")?.dataset.id;
  if (id) await openMessage(id);
});
document.addEventListener("keydown", (event) => {
  if (
    settings ||
    event.defaultPrevented ||
    event.isComposing ||
    event.altKey ||
    event.metaKey ||
    event.ctrlKey ||
    $("dialog[open]")
  )
    return;
  if (event.key === "Escape") {
    if (selected || opening) closeReader();
    return;
  }
  if (
    event.target.matches("input,textarea,select") ||
    event.target.isContentEditable
  )
    return;
  const key = event.key.toLowerCase();
  if (key === "j" || key === "k") {
    event.preventDefault();
    const idx = messages.findIndex((m) => m.id === (opening || selected?.id));
    const next = idx < 0 ? 0 : idx + (key === "j" ? 1 : -1);
    run(async () => {
      if (next === messages.length && hasMore) await loadMessages(true);
      if (messages[next]) await openMessage(messages[next].id);
    })();
    return;
  }
  const shortcuts = {
    r: "#reply",
    a: "#all",
    f: "#forward",
    e: '[data-flag="is_archived"]',
    s: '[data-flag="is_starred"]',
    c: "#compose",
  };
  if (key === "/") {
    event.preventDefault();
    if (matchMedia("(max-width: 720px)").matches) closeReader();
    search.focus();
  } else if (shortcuts[key] && !event.repeat) {
    event.preventDefault();
    $(shortcuts[key])?.click();
  }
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
let deepItem = new URLSearchParams(location.search).get("item");
async function refresh(preferProviderID) {
  if (settings) {
    const [pData, aData] = await Promise.all([
      api("providers"),
      api("accounts"),
      loadRules(),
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
  if (deepItem) {
    const id = deepItem;
    deepItem = null;
    if (!selected) await openMessage(id);
  }
}
$("#refresh").onclick = run(() => refresh());
if (settings) {
  $("main").classList.add("narrow");
  $("#heading").textContent = "Mail Hub";
  $("#settings").hidden = false;
} else $("#inbox").hidden = $("#compose").hidden = $("#syncAll").hidden = false;
run(() => refresh())();
