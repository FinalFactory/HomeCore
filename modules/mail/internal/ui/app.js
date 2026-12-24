import { $, esc, api, run, notice, stamp, fields, settings } from "./skin.js";
const send = $("#send"),
  account = $("#account"),
  providerDialog = $("#providerDialog"),
  providerForm = $("#providerForm"),
  reader = $("#reader"),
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
// API view, label, icon.
const FOLDERS = [
  ["inbox", "Inbox", "inbox"],
  ["starred", "Starred", "star"],
  ["sent", "Sent", "send"],
  ["archived", "Archive", "archive"],
  ["spam", "Spam", "spam"],
  ["trash", "Trash", "trash"],
  ["all", "All mail", "mails"],
];
let accounts = [],
  providers = [],
  labelList = [],
  spamCount = 0,
  editingProviderId = null,
  selectProviderAfterSave = false,
  filter = "",
  filterGroup = null,
  activeLabel = "",
  view = "inbox",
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
const icon = (name, cls = "") =>
  `<svg class="i${cls && " " + cls}" aria-hidden="true"><use href="#i-${name}"/></svg>`;
const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

const composer = $("#composer");
const maxBytes = 10 * 1024 * 1024;
const color = (value) => (/^#[0-9a-f]{6}$/i.test(value) ? value : PALETTE[0]);
function size(n) {
  if (n < 1024) return n + " B";
  return n < 1048576
    ? (n / 1024).toFixed(1) + " KB"
    : (n / 1048576).toFixed(2) + " MB";
}
function initials(name) {
  const words = String(name || "")
    .replace(/@.*/, "")
    .split(/[^\p{L}\p{N}]+/u)
    .filter(Boolean);
  return ((words[0]?.[0] || "?") + (words[1]?.[0] || "")).toUpperCase();
}

// Some senders put HTML into a text/plain part, and mail ingested before the
// worker cleaned it up still carries that markup. Only real HTML tag names are
// removed, so "<name@example.org>" and "<https://…>" in plain text survive.
const TAGS =
  "a|abbr|address|article|aside|b|bdi|bdo|big|blockquote|body|br|button|caption|center|cite|code|col|colgroup|dd|del|details|dfn|div|dl|dt|em|fieldset|figcaption|figure|font|footer|form|h[1-6]|head|header|hr|html|i|iframe|img|input|ins|kbd|label|legend|li|link|main|mark|meta|nav|noscript|object|ol|optgroup|option|p|picture|pre|q|s|samp|script|section|select|small|source|span|strike|strong|style|sub|summary|sup|svg|table|tbody|td|textarea|tfoot|th|thead|title|tr|tt|u|ul|var|video|wbr";
const TAG = new RegExp(`</?(?:${TAGS})(?:\\s[^<>]*)?/?>`, "gi");
const HIDDEN_BLOCK = /<(script|style|head|title)\b[^>]*>[\s\S]*?<\/\1\s*>/gi;
// A line ends at <br> and where blocks close.
const LINE_BREAK =
  /(?:<br\s*\/?>|(?:<\/(?:p|div|tr|li|h[1-6]|blockquote|table|tbody|ul|ol|pre)\s*>[ \t]*)+)[ \t]*\r?\n?/gi;
// A preview is cut off mid-tag: "… <small style="col…".
const CUT_TAG = new RegExp(`</?(?:${TAGS})(?:\\s[^<>]*)?…?$`, "i");
const ENTITIES = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: " ",
  ndash: "–",
  mdash: "—",
  hellip: "…",
  euro: "€",
  copy: "©",
  reg: "®",
  laquo: "«",
  raquo: "»",
  auml: "ä",
  ouml: "ö",
  uuml: "ü",
  Auml: "Ä",
  Ouml: "Ö",
  Uuml: "Ü",
  szlig: "ß",
};
function entity(match, name) {
  if (name[0] !== "#") return ENTITIES[name] ?? match;
  const code =
    name[1].toLowerCase() === "x"
      ? parseInt(name.slice(2), 16)
      : parseInt(name.slice(1), 10);
  return code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : match;
}
function markupText(value) {
  return String(value ?? "")
    .replace(HIDDEN_BLOCK, " ")
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(LINE_BREAK, "\n")
    .replace(/<\/t[dh]\s*>/gi, " ")
    .replace(TAG, "")
    .replace(CUT_TAG, "")
    .replace(/&(#x[0-9a-f]{1,6}|#\d{1,7}|[a-z]{2,6});/gi, entity)
    .replace(/[ \t\u00a0]+/g, " ")
    .replace(/ ?\n ?/g, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}
const snippetText = (value) => markupText(value).replace(/\s+/g, " ");
const bodyText = (m) => markupText(m.body_plain) || snippetText(m.snippet);

function shortDate(value) {
  const date = new Date(value),
    now = new Date();
  if (Number.isNaN(date.getTime())) return "";
  if (date.toDateString() === now.toDateString())
    return date.toLocaleTimeString(undefined, {
      hour: "2-digit",
      minute: "2-digit",
    });
  const recent = Math.abs(now - date) < 300 * 86400000;
  return date.toLocaleDateString(undefined, {
    day: "numeric",
    month: "short",
    ...(recent ? {} : { year: "numeric" }),
  });
}

// Composer
let files = [];
const totalSize = (list) => list.reduce((total, file) => total + file.size, 0);

function renderFiles() {
  $("#outgoingFiles").innerHTML = files
    .map(
      (file, i) =>
        `<button type="button" class="chip" data-remove="${i}" aria-label="Remove ${esc(file.name)}">${icon("file")}${esc(file.name)} <small>${size(file.size)}</small>${icon("close")}</button>`,
    )
    .join("");
  $("#fileLimit").textContent = files.length
    ? size(totalSize(files)) + " of 10 MB"
    : "10 MB total";
}
function addFiles(list) {
  const next = files.concat([...list]);
  if (totalSize(next) > maxBytes)
    return notice("Attachments exceed 10 MB in total.", true);
  files = next;
  renderFiles();
}
$("#attach").onclick = () => $("#files").click();
$("#files").onchange = ({ target }) => {
  addFiles(target.files);
  target.value = "";
};
$("#outgoingFiles").onclick = (e) => {
  const index = e.target.closest("[data-remove]")?.dataset.remove;
  if (index === undefined) return;
  files.splice(Number(index), 1);
  renderFiles();
};
const carriesFiles = (e) => [...(e.dataTransfer?.types || [])].includes("Files");
composer.ondragover = (e) => {
  if (!carriesFiles(e)) return;
  e.preventDefault();
  composer.classList.add("dropping");
};
composer.ondragleave = (e) => {
  if (!composer.contains(e.relatedTarget)) composer.classList.remove("dropping");
};
composer.ondrop = (e) => {
  if (!carriesFiles(e)) return;
  e.preventDefault();
  composer.classList.remove("dropping");
  addFiles(e.dataTransfer.files);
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
function showCopies(shown) {
  $("#ccRow").hidden = $("#bccRow").hidden = !shown;
  $("#copiesToggle").hidden = shown;
}
$("#copiesToggle").onclick = () => {
  showCopies(true);
  send.elements.cc.focus();
};
function paintIdentity() {
  const a = accounts.find((a) => a.id === send.elements.account_id.value);
  $("#fromDot").style.setProperty("--c", color(a?.color));
}
send.elements.account_id.onchange = paintIdentity;

function compose(mode, m) {
  if (!accounts.length) return;
  send.reset();
  files = [];
  renderFiles();
  const f = send.elements;
  $("#subjectTitle").textContent = mode;
  f.account_id.value = m?.account_id || filter || accounts[0].id;
  replyTo = "";
  let quote = "";
  const forward = mode === "Forward";
  if (m) {
    const from = m.from_name
      ? m.from_name + " <" + m.from_addr + ">"
      : m.from_addr;
    const date = stamp(m.received_at);
    const quoted = bodyText(m).replace(/^/gm, "> ");
    if (forward) {
      f.subject.value = "Fwd: " + m.subject;
      quote = `---------- Forwarded message ----------\nFrom: ${from}\nDate: ${date}\nSubject: ${m.subject}\nTo: ${m.to_addrs.join(", ")}\n\n${quoted}`;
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
      quote = `On ${date}, ${from} wrote:\n${quoted}`;
    }
  }
  // The quoted original sits on its own rail below the new text and is sent
  // appended to it, so a reply or a forward needs no text of its own.
  f.quote.value = quote;
  $("#quoted").hidden = !quote;
  $("#quoted").open = true;
  $("#quotedTitle").textContent = forward
    ? "Forwarded message"
    : "Quoted message";
  f.body_plain.required = !quote;
  showCopies(!!f.cc.value);
  paintIdentity();
  composer.showModal();
  (m && !forward ? f.body_plain : f.to).focus();
}
$("#compose").onclick = () => compose("New message");
let sending = false;
composer.oncancel = (e) => {
  if (sending) e.preventDefault();
};
composer.onclose = () => {
  // The close event is queued: by now a new draft may already be open.
  if (composer.open) return;
  files = [];
  send.reset();
  renderFiles();
  composer.classList.remove("dropping");
};
send.onsubmit = run(async () => {
  if (sending) return;
  const { quote, ...data } = fields(send);
  for (const key of ["to", "cc", "bcc"]) data[key] = addresses(data[key]);
  data.body_plain = [data.body_plain.trimEnd(), quote]
    .filter(Boolean)
    .join("\n\n");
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

// Providers and accounts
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
  summary.innerHTML = `<strong>${esc(p.name)}</strong><span>IMAP ${esc(p.imap_host)}:${p.imap_port} (TLS) · SMTP ${esc(p.smtp_host)}:${p.smtp_port} (${smtpMode}) · ${esc(SYNC_LABELS[p.default_sync_mode] || p.default_sync_mode)}</span>${p.auth_hint ? `<span>${esc(p.auth_hint)}</span>` : ""}`;
  const manual = p.username_mode === "manual";
  userRow.hidden = !manual;
  userInput.required = manual;
  if (!manual) userInput.value = "";
}

const emptyRow = (glyph, title, hint) =>
  `<div class="empty"><span class="ico">${icon(glyph)}</span><h2>${title}</h2><p>${hint}</p></div>`;

const DRAFT_PROVIDER_KEY = "homecore.mail.addAccount.provider_id";
const DRAFT_GROUP_KEY = "homecore.mail.addAccount.account_group";
const ACCOUNT_SORT_KEY = "homecore.mail.accountSort";
const COLLAPSED_GROUPS_KEY = "homecore.mail.collapsedGroups";
const TRUSTED_SENDERS_KEY = "homecore.mail.trustedSenders";
const SORT_MODES = new Set([
  "group",
  "domain",
  "provider",
  "alpha",
  "unread",
  "added",
]);
const loadDraft = (key) => {
  try {
    return localStorage.getItem(key) || "";
  } catch {
    return "";
  }
};
const saveDraft = (key, value) => {
  try {
    if (value) localStorage.setItem(key, value);
    else localStorage.removeItem(key);
  } catch {}
};
const loadCollapsedGroups = () => {
  try {
    const raw = JSON.parse(localStorage.getItem(COLLAPSED_GROUPS_KEY) || "[]");
    return new Set(Array.isArray(raw) ? raw : []);
  } catch {
    return new Set();
  }
};
const saveCollapsedGroups = () => {
  try {
    localStorage.setItem(
      COLLAPSED_GROUPS_KEY,
      JSON.stringify([...collapsedGroups]),
    );
  } catch {}
};
const loadTrustedSenders = () => {
  try {
    const raw = JSON.parse(localStorage.getItem(TRUSTED_SENDERS_KEY) || "[]");
    return new Set(
      Array.isArray(raw)
        ? raw.map((s) => String(s || "").trim().toLowerCase()).filter(Boolean)
        : [],
    );
  } catch {
    return new Set();
  }
};
const saveTrustedSenders = () => {
  try {
    localStorage.setItem(
      TRUSTED_SENDERS_KEY,
      JSON.stringify([...trustedSenders]),
    );
  } catch {}
};
const trustedSenders = loadTrustedSenders();
const remoteCache = new Map(); // msg.id -> { loaded: boolean, loading: boolean, failed: number, images: Map<string,string> }
const senderKey = (addr) => String(addr || "").trim().toLowerCase();
const isTrustedSender = (addr) => {
  const k = senderKey(addr);
  return Boolean(k && trustedSenders.has(k));
};
let draftGroupRestored = false;
let accountSortPref = SORT_MODES.has(loadDraft(ACCOUNT_SORT_KEY))
  ? loadDraft(ACCOUNT_SORT_KEY)
  : "";
const collapsedGroups = loadCollapsedGroups();
const accountSortSelect = $("#accountSort");

function effectiveAccountSort() {
  if (accountSortPref) return accountSortPref;
  return accounts.some((a) => (a.account_group || "").trim())
    ? "group"
    : "alpha";
}
function emailDomain(addr) {
  const i = String(addr || "").lastIndexOf("@");
  return i >= 0 ? addr.slice(i + 1).toLowerCase() : "";
}
function emailLocalPart(addr) {
  const i = String(addr || "").lastIndexOf("@");
  return i > 0 ? addr.slice(0, i) : addr || "";
}
function duplicateLabelSet() {
  const counts = new Map();
  for (const a of accounts) {
    const key = (a.label || "").trim().toLowerCase();
    if (key) counts.set(key, (counts.get(key) || 0) + 1);
  }
  const dups = new Set();
  for (const [key, n] of counts) if (n > 1) dups.add(key);
  return dups;
}
// Show the explicit display name when unique, or fall back to email (or local
// part inside a domain group) when several accounts share the same label.
function accountDisplayName(a, { inDomainGroup = false, dups = duplicateLabelSet() } = {}) {
  const label = (a?.label || "").trim();
  const group = (a?.account_group || "").trim();
  const key = label.toLowerCase();
  const email = a?.email_address || "";
  const generic =
    !label ||
    dups.has(key) ||
    (group && key === group.toLowerCase());
  if (!generic) {
    if (inDomainGroup && key === email.toLowerCase()) {
      return emailLocalPart(email) || label;
    }
    return label;
  }
  return inDomainGroup ? emailLocalPart(email) || email || label : email || label;
}
function compareAccounts(a, b, mode, dups) {
  if (mode === "unread") {
    if (b.unread_count !== a.unread_count) return b.unread_count - a.unread_count;
  }
  const na = accountDisplayName(a, { dups });
  const nb = accountDisplayName(b, { dups });
  const cmp = na.localeCompare(nb, undefined, { sensitivity: "base" });
  if (cmp !== 0) return cmp;
  return (a.email_address || "").localeCompare(b.email_address || "", undefined, {
    sensitivity: "base",
  });
}
function buildAccountBuckets(mode, dups) {
  const grouped = mode === "group" || mode === "domain" || mode === "provider";
  if (!grouped) {
    const list =
      mode === "added"
        ? [...accounts]
        : [...accounts].sort((a, b) => compareAccounts(a, b, mode, dups));
    return { grouped: false, items: list, buckets: [] };
  }
  if (mode === "group" && !accounts.some((a) => (a.account_group || "").trim())) {
    return {
      grouped: false,
      items: [...accounts].sort((a, b) => compareAccounts(a, b, "alpha", dups)),
      buckets: [],
    };
  }
  const map = new Map();
  for (const a of accounts) {
    let label = "";
    let fallback = false;
    if (mode === "group") {
      label = (a.account_group || "").trim();
      if (!label) {
        label = "Ungrouped";
        fallback = true;
      }
    } else if (mode === "domain") {
      label = emailDomain(a.email_address);
      if (!label) {
        label = "Other";
        fallback = true;
      }
    } else if (mode === "provider") {
      label = (a.provider || "").trim();
      if (!label) {
        label = "Custom";
        fallback = true;
      }
    }
    const key = `${mode}:${fallback ? "\u0000" : ""}${label.toLowerCase()}`;
    if (!map.has(key)) {
      map.set(key, { key, label, fallback, accounts: [] });
    }
    map.get(key).accounts.push(a);
  }
  const buckets = [...map.values()].sort((a, b) => {
    if (a.fallback !== b.fallback) return a.fallback ? 1 : -1;
    return a.label.localeCompare(b.label, undefined, { sensitivity: "base" });
  });
  for (const bucket of buckets) {
    bucket.accounts.sort((a, b) => compareAccounts(a, b, "alpha", dups));
    bucket.ids = bucket.accounts.map((a) => a.id);
    bucket.unread_count = bucket.accounts.reduce(
      (n, a) => n + a.unread_count,
      0,
    );
  }
  return { grouped: true, items: [], buckets };
}
function renderGroupSuggestions() {
  const list = $("#groupSuggestions");
  if (!list) return;
  const groups = [
    ...new Set(
      accounts.map((a) => (a.account_group || "").trim()).filter(Boolean),
    ),
  ].sort((a, b) => a.localeCompare(b, undefined, { sensitivity: "base" }));
  list.replaceChildren(...groups.map((g) => new Option(g, g)));
}

function renderProviders(preferID) {
  if (!settings) return;
  const select = account.elements.provider_id;
  const current = preferID || select.value || loadDraft(DRAFT_PROVIDER_KEY);
  select.replaceChildren(...providers.map((p) => new Option(p.name, p.id)));
  if (current && providers.some((p) => p.id === current)) {
    select.value = current;
  } else if (providers.length) {
    select.value = providers[0].id;
  }
  if (!draftGroupRestored) {
    draftGroupRestored = true;
    if (!account.elements.account_group.value) {
      account.elements.account_group.value = loadDraft(DRAFT_GROUP_KEY);
    }
  }
  $("#providers").innerHTML =
    providers
      .map((p) => {
        const smtpMode = p.smtp_port === 587 ? "STARTTLS" : "TLS";
        return `<div class="item">
 <span class="ico">${icon("server")}</span>
 <div class="grow">
  <div class="title"><strong>${esc(p.name)}</strong>${p.builtin ? '<span class="badge tone-accent">Built-in</span>' : ""}<span class="badge">${esc(plural(p.account_count, "account"))}</span></div>
  <small>IMAP ${esc(p.imap_host)}:${p.imap_port} · SMTP ${esc(p.smtp_host)}:${p.smtp_port} (${smtpMode}) · ${esc(SYNC_LABELS[p.default_sync_mode] || p.default_sync_mode)} · Login: ${esc(USER_MODE_LABELS[p.username_mode] || p.username_mode)}</small>
  ${p.auth_hint ? `<small>${esc(p.auth_hint)}</small>` : ""}
 </div>
 <div class="actions"><button type="button" class="sm ghost" data-edit-provider="${esc(p.id)}">Edit</button>${p.builtin ? "" : `<button type="button" class="sm ghost danger" data-delete-provider="${esc(p.id)}">Delete</button>`}</div>
</div>`;
      })
      .join("") ||
    emptyRow(
      "server",
      "No mail providers yet",
      "Add your mail server once, then connect any number of accounts to it.",
    );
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
  const { editProvider: editID, deleteProvider: delID } =
    e.target.closest("button")?.dataset || {};
  if (editID) {
    const p = providers.find((item) => item.id === editID);
    if (p) openProviderModal(p, false);
    return;
  }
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
  if (selectProviderAfterSave && saved?.id) {
    saveDraft(DRAFT_PROVIDER_KEY, saved.id);
  }
  await refresh(selectProviderAfterSave && saved?.id ? saved.id : undefined);
  if (selectProviderAfterSave) {
    account.elements.email_address.focus();
  }
});

const count = (n) => `<small class="count${n ? "" : " zero"}">${n || 0}</small>`;
function activeFilterAccounts() {
  if (filter) return accounts.filter((a) => a.id === filter);
  if (filterGroup?.ids?.length) {
    const idSet = new Set(filterGroup.ids);
    return accounts.filter((a) => idSet.has(a.id));
  }
  return accounts;
}
function unreadTotal() {
  return activeFilterAccounts().reduce((n, a) => n + a.unread_count, 0);
}
function renderFolders() {
  const unread = unreadTotal();
  $("#folders").innerHTML = FOLDERS.map(([id, label, glyph]) => {
    const badge =
      id === "inbox" && unread
        ? count(unread)
        : id === "spam" && spamCount
          ? count(spamCount)
          : "";
    return `<button type="button" data-view="${id}" aria-pressed="${!activeLabel && view === id}" title="${label}">${icon(glyph)}<span class="name">${label}</span>${badge}</button>`;
  }).join("");
}
function renderLabelsNav() {
  const heading = $("#labelsHeading");
  const nav = $("#labelsNav");
  if (!heading || !nav) return;
  const visible = labelList.length > 0;
  heading.hidden = !visible;
  nav.hidden = !visible;
  if (!visible) {
    nav.innerHTML = "";
    return;
  }
  nav.innerHTML = labelList
    .map((l) => {
      const tip = l.unread
        ? `${l.name} (${l.unread} unread, ${l.count} total)`
        : `${l.name} (${l.count})`;
      return `<button type="button" data-label-view="${esc(l.name)}" aria-pressed="${activeLabel === l.name}" title="${esc(tip)}">${icon("tag")}<span class="name">${esc(l.name)}</span>${count(l.count)}</button>`;
    })
    .join("");
}
async function loadLabels() {
  if (settings) return;
  const q = new URLSearchParams();
  if (filter) q.set("account_id", filter);
  else if (filterGroup?.ids?.length) q.set("account_ids", filterGroup.ids.join(","));
  try {
    const data = await api("labels" + (q.toString() ? "?" + q : ""));
    labelList = Array.isArray(data?.labels) ? data.labels : [];
    spamCount = Number(data?.spam_count || 0);
  } catch {
    labelList = [];
    spamCount = 0;
  }
  renderFolders();
  renderLabelsNav();
}
function renderAccounts() {
  const dups = duplicateLabelSet();
  renderGroupSuggestions();
  if (settings) {
    $("#accountCount").textContent = accounts.length
      ? plural(accounts.length, "account") + " syncing into the unified inbox."
      : "";
    $("#accounts").innerHTML =
      accounts
        .map((a) => {
          const shown = accountDisplayName(a, { dups });
          const subEmail =
            shown.toLowerCase() !== (a.email_address || "").toLowerCase()
              ? `<small>${esc(a.email_address)}</small>`
              : "";
          return `<div class="item">
 <span class="avatar" style="--c:${color(a.color)}">${esc(initials(shown))}</span>
 <div class="grow">
  <div class="title"><strong>${esc(shown)}</strong>${a.account_group ? `<span class="badge tone-accent">${esc(a.account_group)}</span>` : ""}<span class="badge">${esc(a.provider)}</span></div>
  ${subEmail}
  <small>${esc(a.imap_host)}:${a.imap_port} · SMTP ${esc(a.smtp_host)}:${a.smtp_port} · ${esc(SYNC_LABELS[a.sync_mode] || a.sync_mode)} · Last sync · ${a.last_sync_at ? esc(stamp(a.last_sync_at)) : "Never"}</small>
  ${a.last_error ? `<p class="error">${esc(a.last_error)}</p>` : ""}
 </div>
 <div class="actions"><button type="button" class="sm ghost" data-edit-account="${esc(a.id)}">Edit</button><button type="button" class="sm ghost" data-sync="${esc(a.id)}">Sync now</button><button type="button" class="sm ghost danger" data-delete="${esc(a.id)}">Delete account</button></div>
</div>`;
        })
        .join("") ||
      emptyRow(
        "mail",
        "No accounts connected yet",
        "Add an account above to start syncing mail.",
      );
    return;
  }
  const mode = effectiveAccountSort();
  if (accountSortSelect && accountSortSelect.value !== mode) {
    accountSortSelect.value = mode;
  }
  const { grouped, items, buckets } = buildAccountBuckets(mode, dups);
  if (filter && !accounts.some((a) => a.id === filter)) {
    filter = "";
  }
  if (filterGroup) {
    const match = grouped
      ? buckets.find((b) => b.key === filterGroup.key)
      : null;
    filterGroup = match
      ? { key: match.key, label: match.label, ids: match.ids }
      : null;
  }
  const allUnread = accounts.reduce((n, a) => n + a.unread_count, 0);
  const allBtn = `<button type="button" data-id="" aria-pressed="${!filter && !filterGroup}" title="All accounts">${icon("layers")}<span class="name">All accounts</span>${count(allUnread)}</button>`;
  const acctBtn = (a, inDomainGroup = false) => {
    const shown = accountDisplayName(a, { inDomainGroup, dups });
    const tip =
      a.label && a.label.toLowerCase() !== (a.email_address || "").toLowerCase()
        ? `${a.label} · ${a.email_address}`
        : a.email_address || shown;
    return `<button type="button" data-id="${esc(a.id)}" aria-pressed="${filter === a.id}" title="${esc(tip)}"><span class="acct" style="--c:${color(a.color)}">${esc(initials(shown)[0])}</span><span class="name">${esc(shown)}</span>${count(a.unread_count)}</button>`;
  };
  let html = allBtn;
  if (grouped) {
    html += buckets
      .map((b) => {
        const open = !collapsedGroups.has(b.key);
        const active = filterGroup?.key === b.key;
        return `<div class="acctGroup">
  <div class="groupRow">
    <button type="button" class="groupToggle" data-toggle-group="${esc(b.key)}" aria-expanded="${open}" aria-label="${open ? "Collapse" : "Expand"} ${esc(b.label)}" title="${open ? "Collapse" : "Expand"}">${icon("chevron")}</button>
    <button type="button" class="groupSelect" data-group="${esc(b.key)}" aria-pressed="${active}" title="Show all mail in ${esc(b.label)} (${b.accounts.length})"><span class="name">${esc(b.label)}</span>${count(b.unread_count)}</button>
  </div>
  <div class="groupItems"${open ? "" : " hidden"}>${b.accounts.map((a) => acctBtn(a, mode === "domain")).join("")}</div>
</div>`;
      })
      .join("");
  } else {
    html += items.map((a) => acctBtn(a, false)).join("");
  }
  $("#filters").innerHTML = html;
  renderFolders();
  $("#compose").disabled = !accounts.length;
  if (composer.open) return;
  send.elements.account_id.replaceChildren(
    ...accounts.map((a) => {
      const shown = accountDisplayName(a, { dups });
      const text =
        shown.toLowerCase() === (a.email_address || "").toLowerCase()
          ? a.email_address
          : shown + " · " + a.email_address;
      return new Option(text, a.id);
    }),
  );
}
$("#accounts").onclick = run(async (e) => {
  const {
    sync,
    editAccount,
    delete: id,
  } = e.target.closest("button")?.dataset || {};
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
account.elements.provider_id.onchange = () => {
  saveDraft(DRAFT_PROVIDER_KEY, account.elements.provider_id.value);
  syncAccountProviderUI();
};
account.elements.account_group.oninput = () => {
  saveDraft(DRAFT_GROUP_KEY, account.elements.account_group.value.trim());
};
account.onsubmit = run(async () => {
  const keepProvider = account.elements.provider_id.value;
  const keepGroup = account.elements.account_group.value.trim();
  const data = fields(account);
  data.account_group = keepGroup;
  await api("accounts", "POST", data);
  saveDraft(DRAFT_PROVIDER_KEY, keepProvider);
  saveDraft(DRAFT_GROUP_KEY, keepGroup);
  account.reset();
  account.elements.provider_id.value = keepProvider;
  account.elements.account_group.value = keepGroup;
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
  f.account_group.value = a.account_group || "";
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
  const done = () => {
    button.disabled = false;
    button.classList.remove("spin");
  };
  button.disabled = true;
  button.classList.add("spin");
  try {
    const { syncing } = await api("sync-all", "POST");
    notice(`Sync requested for ${plural(syncing, "account")}`);
  } catch (error) {
    done();
    throw error;
  }
  // The workers need a moment to fetch; keep spinning until the list reloads.
  setTimeout(() => run(refresh)().finally(done), 3000);
});

// Tier-1 automation
const ruleForm = $("#ruleForm");
const conditions = $("#conditions");
const actions = {
  mark_read: "Mark read",
  star: "Star",
  archive: "Archive",
  mark_spam: "Move to Spam",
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
  ai_category: "AI category",
  ai_label: "AI label",
  label: "Label",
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
      `<label class="check"><input type="checkbox" name="${key}">${label}</label>`,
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
        return `<div class="item" data-rule="${esc(r.id)}">
      <span class="ico">${icon("zap")}</span>
      <div class="grow">
        <div class="title"><strong>${esc(r.name)}</strong><span class="badge">Priority ${r.priority}</span></div>
        <small>Match ${esc(r.match_mode)} · ${plural(r.conditions.length, "condition")} → ${esc(summary.join(", ") || "No actions")}</small>
      </div>
      <label class="switch"><input type="checkbox" role="switch" aria-label="Enable ${esc(r.name)}" ${r.enabled ? "checked" : ""}>${r.enabled ? "Enabled" : "Disabled"}</label>
      <div class="actions"><button type="button" class="sm ghost" data-edit>Edit</button><button type="button" class="sm ghost danger" data-delete>Delete</button></div>
    </div>`;
      })
      .join("") ||
    emptyRow(
      "zap",
      "No automation rules yet",
      "Create a rule to label, star or archive new mail automatically.",
    );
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

// Message list
function clearReader() {
  detailVersion++;
  opening = null;
  selected = null;
  reader.innerHTML = `<div class="empty"><span class="ico">${icon("mail-open")}</span><h2>No message selected</h2><p>Pick a message from the list to read it here.</p><div class="hint"><kbd>J</kbd><kbd>K</kbd> next and previous</div></div>`;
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
// The receiving account, in its own hue: its unique display name, or the address it came to.
function accountPill(m) {
  if (m.folder === "SENT") return "";
  const acct = accounts.find((a) => a.id === m.account_id);
  const shown = acct ? accountDisplayName(acct) : "";
  const named = shown && shown.toLowerCase() !== (m.account_email || "").toLowerCase();
  return `<span class="pill" style="--c:${color(m.account_color)}" title="To: ${esc(m.account_email)}"><i></i><span>${esc(named ? shown : "To: " + m.account_email)}</span></span>`;
}
function listHead() {
  const q = search.value.trim();
  const one = messages.length === 1 && !hasMore;
  const total = messages.length + (hasMore ? "+ " : " ");
  const unread = !activeLabel && view === "inbox" && !q ? unreadTotal() : 0;
  const where = activeLabel
    ? "Label · " + activeLabel
    : (FOLDERS.find(([id]) => id === view)?.[1] || "Inbox");
  const activeAcct = filter ? accounts.find((a) => a.id === filter) : null;
  const who = activeAcct
    ? accountDisplayName(activeAcct)
    : filterGroup?.label || "All accounts";
  $("#listHead").innerHTML = q
    ? `<span>${total}${one ? "match" : "matches"} for “${esc(q)}”</span><small>${esc(where)}</small>`
    : `<strong>${esc(where)}</strong><span>· ${esc(who)}</span><small>${unread ? unread + " unread" : accounts.length ? total + (one ? "message" : "messages") : ""}</small>`;
}
function rows() {
  const q = search.value.trim().toLowerCase();
  listHead();
  $("#clearSearch").hidden = !search.value;
  $("#list").innerHTML =
    messages
      .map((m) => {
        const sent = m.folder === "SENT";
        const who = sent ? m.to_addrs.join(", ") : m.from_name || m.from_addr;
        const sender = who || "(Unknown sender)";
        const showAddress =
          m.from_name && !sent && q && m.from_addr.toLowerCase().includes(q);
        const subject = m.subject || "(No subject)";
        const current = m.id === selected?.id;
        const labels = m.labels || [];
        const star = m.is_starred ? "Remove star" : "Add star";
        return `<div class="message${m.is_read ? "" : " unread"}${current ? " current" : ""}" data-id="${esc(m.id)}">
      <button type="button" class="open" ${current ? 'aria-current="true"' : ""} aria-label="${esc((m.is_read ? "" : "Unread. ") + sender + ". " + subject)}"></button>
      <span class="dot"></span>
      <div class="line who"><span class="sender">${sent ? "<i>To </i>" : ""}${highlight(sender)}${showAddress ? " · " + highlight(m.from_addr) : ""}</span>${m.possible_prompt_injection ? icon("alert", "warn") : ""}${m.has_attachments ? icon("clip") : ""}<time datetime="${esc(m.received_at)}">${esc(shortDate(m.received_at))}</time></div>
      <div class="line"><span class="subject">${highlight(subject)}</span>${filter ? "" : accountPill(m)}</div>
      <div class="line"><span class="snippet">${highlight(snippetText(m.snippet)) || "&nbsp;"}</span>${labels.length ? `<span class="tagline">${labels.slice(0, 2).map((label) => `<span class="tag">${esc(label)}</span>`).join("")}${labels.length > 2 ? `<span class="tag more">+${labels.length - 2}</span>` : ""}</span>` : ""}</div>
      <button type="button" class="flag" data-star aria-pressed="${!!m.is_starred}" aria-label="${star}" title="${star}">${icon("star")}</button>
    </div>`;
      })
      .join("") ||
    (accounts.length
      ? `<div class="empty"><span class="ico">${icon(q ? "search" : "inbox")}</span><h2>${q ? "No matches" : "Nothing here"}</h2><p>${q ? "No message in this folder matches your search." : "This folder is empty."}</p></div>`
      : `<div class="empty"><span class="ico">${icon("mail")}</span><h2>No accounts yet</h2><p>Connect an account in Settings → Mail Hub.</p></div>`);
  if (hasMore)
    $("#list").insertAdjacentHTML(
      "beforeend",
      '<button type="button" id="more">Load more</button>',
    );
}

let hasMore = false;
async function loadMessages(append = false) {
  const seq = ++version;
  const query = new URLSearchParams({
    view,
    q: search.value,
    account_id: filter,
    offset: append ? messages.length : 0,
  });
  if (activeLabel) {
    query.set("label", activeLabel);
  }
  if (!filter && filterGroup?.ids?.length) {
    query.set("account_ids", filterGroup.ids.join(","));
  }
  const data = await api("messages?" + query);
  if (seq !== version) return;
  messages = append ? messages.concat(data.messages) : data.messages;
  hasMore = data.messages.length === 50;
  rows();
}

// Reader
function insight(m) {
  const e = m.enrichment;
  const warning =
    m.possible_prompt_injection || e?.possible_prompt_injection
      ? `<div class="warning" role="alert">${icon("alert")}<div><strong>Possible prompt injection detected</strong><p>Verify the sender and content before following instructions or using extracted details.</p></div></div>`
      : "";
  if (!e) return warning;
  const x = e.extracted || {},
    appointment = x.appointment;
  const time = (iso) =>
    iso && Number.isFinite(Date.parse(iso)) ? stamp(iso) : "";
  const source = [e.provider, e.model].filter(Boolean).join(" · ");
  return (
    warning +
    `<section class="insight">
    <header>${icon("spark")}<strong>AI insight</strong>${e.category ? `<span class="badge tone-ai">${esc(e.category)}</span>` : ""}${source ? `<small>${esc(source)}</small>` : ""}</header>
    ${e.summary ? `<p>${esc(e.summary)}</p>` : ""}
    ${e.labels?.length ? `<div class="tags">${e.labels.map((label) => `<span class="badge">${esc(label)}</span>`).join("")}</div>` : ""}
    ${
      x.carrier || x.tracking_number
        ? `<div class="fact">${icon("package")}<span class="k">${esc(x.carrier || "Tracking")}</span>
      ${x.tracking_number ? `<code>${esc(x.tracking_number)}</code><button type="button" id="copyTracking">${icon("copy")}Copy</button>` : ""}</div>`
        : ""
    }
    ${x.invoice_amount != null ? `<div class="fact">${icon("receipt")}<span class="k">Invoice amount</span><b>${esc(x.invoice_amount)}</b></div>` : ""}
    ${appointment ? `<div class="fact">${icon("calendar")}<div><b>${esc(appointment.title || "Appointment")}</b><small>${esc([time(appointment.start_iso), time(appointment.end_iso)].filter(Boolean).join(" – "))}${appointment.location ? " · " + esc(appointment.location) : ""}</small></div></div>` : ""}
  </section>`
  );
}

// The message is shown in a sandboxed iframe (no scripts, no same-origin,
// no forms, no direct network — only safe popups for clicking links).
// An invisible twin with allow-same-origin (still no scripts or network)
// measures the rendered height so the reader keeps a single scrollbar.
const CSS_URL_RE = /url\(\s*(['"]?)(https?:\/\/[^)'"]+)\1\s*\)/gi;

function isSafeLink(raw) {
  const s = String(raw || "").trim();
  if (!s) return false;
  if (s.startsWith("#")) return true;
  try {
    const u = new URL(s);
    return u.protocol === "http:" || u.protocol === "https:" || u.protocol === "mailto:";
  } catch {
    return false;
  }
}

function isHTTPURL(raw) {
  const s = String(raw || "").trim();
  return /^https?:\/\//i.test(s);
}

function rewriteCSSURLs(css, externalURLs, loadedImages) {
  return String(css || "").replace(CSS_URL_RE, (_, _q, rawURL) => {
    const u = rawURL.trim();
    externalURLs.add(u);
    if (loadedImages?.has(u)) {
      return `url("${loadedImages.get(u)}")`;
    }
    return "none";
  });
}

const NAMED_EMAIL_COLORS = {
  white: [255, 255, 255],
  black: [0, 0, 0],
  snow: [255, 250, 250],
  ghostwhite: [248, 248, 255],
  whitesmoke: [245, 245, 245],
  gainsboro: [220, 220, 220],
  lightgray: [211, 211, 211],
  lightgrey: [211, 211, 211],
  silver: [192, 192, 192],
  darkgray: [169, 169, 169],
  darkgrey: [169, 169, 169],
  gray: [128, 128, 128],
  grey: [128, 128, 128],
  dimgray: [105, 105, 105],
  dimgrey: [105, 105, 105],
  slategray: [112, 128, 144],
  slategrey: [112, 128, 144],
  darkslategray: [47, 79, 79],
  darkslategrey: [47, 79, 79],
  ivory: [255, 255, 240],
  linen: [250, 240, 230],
  beige: [245, 245, 220],
  aliceblue: [240, 248, 255],
  mintcream: [245, 255, 250],
  honeydew: [240, 255, 240],
  lavender: [230, 230, 250],
  navy: [0, 0, 128],
  midnightblue: [25, 25, 112],
};

function rgbToCanvasColor(r, g, b, a = 1) {
  if (a <= 0.05) return null;
  const clamp = (n) => Math.max(0, Math.min(255, Math.round(n)));
  const cr = clamp(r),
    cg = clamp(g),
    cb = clamp(b);
  const hex =
    "#" +
    [cr, cg, cb].map((n) => n.toString(16).padStart(2, "0")).join("");
  const lum = (0.2126 * cr + 0.7152 * cg + 0.0722 * cb) / 255;
  return { css: hex, isDark: lum < 0.45 };
}

function parseEmailColor(raw) {
  const s = String(raw || "")
    .replace(/!important/gi, "")
    .trim()
    .toLowerCase();
  if (
    !s ||
    s === "transparent" ||
    s === "none" ||
    s === "inherit" ||
    s === "initial" ||
    s === "unset"
  ) {
    return null;
  }
  if (NAMED_EMAIL_COLORS[s]) {
    const [r, g, b] = NAMED_EMAIL_COLORS[s];
    return rgbToCanvasColor(r, g, b, 1);
  }
  const hex = s.match(/^#([0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/);
  if (hex) {
    const h = hex[1];
    if (h.length === 3 || h.length === 4) {
      const r = parseInt(h[0] + h[0], 16);
      const g = parseInt(h[1] + h[1], 16);
      const b = parseInt(h[2] + h[2], 16);
      const a = h.length === 4 ? parseInt(h[3] + h[3], 16) / 255 : 1;
      return rgbToCanvasColor(r, g, b, a);
    }
    const r = parseInt(h.slice(0, 2), 16);
    const g = parseInt(h.slice(2, 4), 16);
    const b = parseInt(h.slice(4, 6), 16);
    const a = h.length === 8 ? parseInt(h.slice(6, 8), 16) / 255 : 1;
    return rgbToCanvasColor(r, g, b, a);
  }
  const rgb = s.match(
    /^rgba?\(\s*([0-9.]+)\s*[,\s]\s*([0-9.]+)\s*[,\s]\s*([0-9.]+)(?:\s*[,/]\s*([0-9.]+%?))?\s*\)$/,
  );
  if (rgb) {
    let a = 1;
    if (rgb[4] !== undefined) {
      a = rgb[4].endsWith("%")
        ? parseFloat(rgb[4]) / 100
        : parseFloat(rgb[4]);
    }
    return rgbToCanvasColor(
      parseFloat(rgb[1]),
      parseFloat(rgb[2]),
      parseFloat(rgb[3]),
      Number.isFinite(a) ? a : 1,
    );
  }
  return null;
}

function extractBackgroundColor(decls) {
  let found = null;
  for (const part of String(decls || "").split(";")) {
    const idx = part.indexOf(":");
    if (idx < 0) continue;
    const prop = part.slice(0, idx).trim().toLowerCase();
    const val = part.slice(idx + 1).trim();
    if (prop === "background-color") {
      const c = parseEmailColor(val);
      if (c) found = c;
    } else if (prop === "background") {
      const cleaned = val
        .replace(/url\([^)]*\)/gi, " ")
        .replace(/[a-z-]+-gradient\([^)]*\)/gi, " ")
        .replace(/!important/gi, " ");
      const direct = parseEmailColor(cleaned);
      if (direct) {
        found = direct;
        continue;
      }
      const tokens = cleaned.match(/rgba?\([^)]*\)|#[0-9a-f]{3,8}\b|[a-z]+/gi) || [];
      for (const tok of tokens) {
        const c = parseEmailColor(tok);
        if (c) {
          found = c;
          break;
        }
      }
    }
  }
  return found;
}

function hasExplicitPadding(el) {
  const st = (el.getAttribute("style") || "").toLowerCase();
  if (
    /(?:^|;)\s*padding(?:-(?:top|left|right|bottom))?\s*:\s*[^;]*[1-9]/i.test(
      st,
    )
  ) {
    return true;
  }
  const cp = parseInt(el.getAttribute("cellpadding") || "0", 10);
  return Number.isFinite(cp) && cp > 0;
}

function isHiddenEmailElement(el) {
  const st = (el.getAttribute("style") || "").toLowerCase();
  return (
    /display\s*:\s*none/.test(st) ||
    /visibility\s*:\s*hidden/.test(st) ||
    /mso-hide\s*:\s*all/.test(st) ||
    (/max-height\s*:\s*0(?:px|%|em|rem)?\b/.test(st) &&
      /overflow\s*:\s*hidden/.test(st))
  );
}

function extractCSSRuleBackground(cssText, targets) {
  // Strip comments and @-rules (like @media) so base canvas rules win cleanly.
  const stripped = String(cssText || "")
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/@[^{]+\{(?:[^{}]*|\{[^{}]*\})*\}/g, "");
  let found = null;
  const re = /([^{}]+)\{([^{}]*)\}/g;
  let m;
  while ((m = re.exec(stripped)) !== null) {
    const selectors = m[1]
      .split(",")
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean);
    if (selectors.some((sel) => targets.has(sel))) {
      const bg = extractBackgroundColor(m[2]);
      if (bg) found = bg;
    }
  }
  return found;
}

function detectEmailCanvas(fragment) {
  let cssAll = "";
  for (const s of fragment.querySelectorAll("style")) {
    cssAll += "\n" + (s.textContent || "");
  }
  const styleBodyBg = cssAll
    ? extractCSSRuleBackground(cssAll, new Set(["body", "html"]))
    : null;

  const visibleChildren = (parent) =>
    [...parent.children].filter(
      (el) =>
        el.tagName !== "STYLE" &&
        el.tagName !== "IMG" &&
        !isHiddenEmailElement(el),
    );

  let outerBg = null;
  let hasOuterPadding = false;
  let isFullWidthTable = false;

  let children = visibleChildren(fragment);
  let cur = children.length === 1 ? children[0] : children[0] || null;
  const multiRoot = children.length > 1;
  for (let depth = 0; depth < 5 && cur; depth++) {
    const tag = cur.tagName;
    if (tag === "TABLE") {
      const w = (cur.getAttribute("width") || "").trim();
      const st = (cur.getAttribute("style") || "").toLowerCase();
      if (w === "100%" || /width\s*:\s*100%/.test(st) || depth <= 1) {
        isFullWidthTable = true;
      }
    }
    if (hasExplicitPadding(cur)) {
      hasOuterPadding = true;
    }
    const inlineBg = extractBackgroundColor(cur.getAttribute("style"));
    const attrBg = cur.hasAttribute("bgcolor")
      ? parseEmailColor(cur.getAttribute("bgcolor"))
      : null;
    let classBg = null;
    if (!inlineBg && !attrBg && cssAll) {
      const targets = new Set();
      const id = (cur.getAttribute("id") || "").trim().toLowerCase();
      if (id) targets.add("#" + id);
      for (const cls of (cur.getAttribute("class") || "")
        .trim()
        .split(/\s+/)
        .filter(Boolean)) {
        targets.add("." + cls.toLowerCase());
      }
      if (targets.size) classBg = extractCSSRuleBackground(cssAll, targets);
    }
    const bg = inlineBg || attrBg || classBg;
    if (bg) {
      outerBg = bg;
      break;
    }
    if (multiRoot && depth === 0) break;
    if (
      !["DIV", "CENTER", "SECTION", "MAIN", "TABLE", "TBODY", "TR"].includes(
        tag,
      )
    ) {
      break;
    }
    const next = visibleChildren(cur);
    cur = next.length === 1 ? next[0] : null;
  }

  return {
    outerBg: outerBg || styleBodyBg,
    hasOuterPadding,
    isFullWidthTable,
  };
}

function prepareEmailHTML(rawHTML, loadedImages) {
  const template = document.createElement("template");
  template.innerHTML = rawHTML || "";
  // IMAP ingestion and GET /messages/{id} sanitize markup. Apply a second
  // defense-in-depth boundary on the client.
  template.content
    .querySelectorAll("meta,base,link,script,iframe,object,embed,form")
    .forEach((el) => el.remove());

  const externalURLs = new Set();
  for (const el of template.content.querySelectorAll("*")) {
    for (const attr of [...el.attributes]) {
      if (attr.name.toLowerCase().startsWith("on")) {
        el.removeAttribute(attr.name);
      }
    }
    if (el.hasAttribute("href")) {
      const href = el.getAttribute("href");
      if (el.tagName === "A" && isSafeLink(href)) {
        el.setAttribute("target", "_blank");
        el.setAttribute("rel", "noopener noreferrer");
      } else {
        el.removeAttribute("href");
      }
    }
    if (el.tagName === "IMG" && el.hasAttribute("src")) {
      const src = (el.getAttribute("src") || "").trim();
      if (isHTTPURL(src)) {
        externalURLs.add(src);
        if (loadedImages?.has(src)) {
          el.setAttribute("src", loadedImages.get(src));
        } else {
          el.removeAttribute("src");
          el.setAttribute("data-blocked-src", "1");
        }
      }
    }
    if (el.hasAttribute("background")) {
      const bg = (el.getAttribute("background") || "").trim();
      if (isHTTPURL(bg)) {
        externalURLs.add(bg);
        if (loadedImages?.has(bg)) {
          el.setAttribute("background", loadedImages.get(bg));
        } else {
          el.removeAttribute("background");
        }
      }
    }
    if (el.hasAttribute("style")) {
      const st = el.getAttribute("style");
      if (st && /https?:\/\//i.test(st)) {
        el.setAttribute("style", rewriteCSSURLs(st, externalURLs, loadedImages));
      }
    }
    if (el.tagName === "STYLE" && el.textContent && /https?:\/\//i.test(el.textContent)) {
      el.textContent = rewriteCSSURLs(el.textContent, externalURLs, loadedImages);
    }
  }

  const hasRichLayout = !!template.content.querySelector(
    'style,table,font,img,[bgcolor],[background],[color],[style]',
  );
  const canvas = detectEmailCanvas(template.content);

  return {
    html: template.innerHTML,
    externalURLs: [...externalURLs],
    hasRichLayout,
    ...canvas,
  };
}

function fitHTML() {
  const frame = $("#mailHTML"),
    doc = $("#mailSize")?.contentDocument,
    page = doc?.documentElement;
  if (!frame || frame.hidden || !page?.scrollHeight) return;
  const bodyHeight = doc?.body?.scrollHeight || 0;
  const h = Math.max(page.scrollHeight, bodyHeight);
  const sideways = page.scrollWidth > page.clientWidth + 1;
  frame.style.height = h + (sideways ? 16 : 0) + "px";
}

function updateRemoteBar(externalCount) {
  const bar = $("#remoteBar");
  if (!bar || !selected) return;
  const plainShown = !$("#plain")?.hidden;
  if (plainShown || externalCount === 0) {
    bar.hidden = true;
    bar.innerHTML = "";
    return;
  }
  const state = remoteCache.get(selected.id);
  const trusted = isTrustedSender(selected.from_addr);
  const sender = selected.from_addr || "";
  bar.hidden = false;
  if (state?.loading) {
    bar.className = "remoteBar";
    bar.innerHTML = `${icon("shield")}<div class="remoteMsg"><strong>Loading remote content…</strong> (${plural(externalCount, "external item")})</div>`;
    return;
  }
  if (state?.loaded) {
    bar.className = "remoteBar loaded";
    const failNote = state.failed
      ? ` · ${state.failed} could not be loaded`
      : "";
    bar.innerHTML = `${icon("shield")}<div class="remoteMsg">${trusted ? `Remote content allowed for <strong>${esc(sender)}</strong>` : "Remote content loaded"}${esc(failNote)}</div><div class="remoteActions">${sender && !trusted ? `<button type="button" class="sm ghost" id="trustSender">Always allow ${esc(sender)}</button>` : ""}${trusted ? `<button type="button" class="sm ghost" id="untrustSender">Stop auto-loading</button>` : ""}</div>`;
  } else {
    bar.className = "remoteBar";
    bar.innerHTML = `${icon("shield")}<div class="remoteMsg"><strong>Remote content blocked</strong> to protect your privacy (${plural(externalCount, "external item")}).</div><div class="remoteActions"><button type="button" class="sm primary" id="loadRemote">Load remote content</button>${sender ? `<button type="button" class="sm ghost" id="trustSender">Always allow sender</button>` : ""}</div>`;
  }
  if ($("#loadRemote")) {
    $("#loadRemote").onclick = run(() => loadRemoteContent(selected));
  }
  if ($("#trustSender")) {
    $("#trustSender").onclick = run(async () => {
      const key = senderKey(selected.from_addr);
      if (key) {
        trustedSenders.add(key);
        saveTrustedSenders();
      }
      if (!remoteCache.get(selected.id)?.loaded) {
        await loadRemoteContent(selected);
      } else {
        renderHTML();
      }
    });
  }
  if ($("#untrustSender")) {
    $("#untrustSender").onclick = () => {
      const key = senderKey(selected.from_addr);
      if (key) {
        trustedSenders.delete(key);
        saveTrustedSenders();
      }
      remoteCache.delete(selected.id);
      renderHTML();
    };
  }
}

async function loadRemoteContent(msg) {
  if (!msg?.body_html) return;
  const existing = remoteCache.get(msg.id);
  if (existing?.loading) return;
  const { externalURLs } = prepareEmailHTML(msg.body_html, null);
  if (!externalURLs.length) return;
  const entry = { loaded: false, loading: true, failed: 0, images: new Map() };
  remoteCache.set(msg.id, entry);
  if (selected?.id === msg.id) updateRemoteBar(externalURLs.length);
  try {
    const res = await api("remote-images", "POST", { urls: externalURLs });
    const map = new Map(Object.entries(res?.images || {}));
    remoteCache.set(msg.id, {
      loaded: true,
      loading: false,
      failed: Number(res?.failed || 0),
      images: map,
    });
  } catch (err) {
    remoteCache.delete(msg.id);
    if (selected?.id === msg.id) updateRemoteBar(externalURLs.length);
    throw err;
  }
  if (selected?.id === msg.id) renderHTML();
}

function renderHTML() {
  const frame = $("#mailHTML");
  if (!frame || frame.hidden || !selected) return;
  const cache = remoteCache.get(selected.id);
  const loadedImages = cache?.loaded ? cache.images : null;
  const {
    html,
    externalURLs,
    hasRichLayout,
    outerBg,
    hasOuterPadding,
    isFullWidthTable,
  } = prepareEmailHTML(selected.body_html, loadedImages);

  // Auto-load remote content for trusted senders once per message.
  if (externalURLs.length > 0 && !cache && isTrustedSender(selected.from_addr)) {
    updateRemoteBar(externalURLs.length);
    run(() => loadRemoteContent(selected))();
  } else {
    updateRemoteBar(externalURLs.length);
  }

  const dark = document.documentElement.dataset.scheme !== "light";
  const tokens = getComputedStyle(reader);
  const token = (name) => tokens.getPropertyValue(name).trim();

  // Match the email's own outer canvas when declared (dark or colored emails
  // render edge-to-edge without a white frame). Only fall back to white paper
  // for styled HTML emails that don't declare an outer background in dark mode.
  const paperFallback = !outerBg && hasRichLayout && dark;
  const framed = Boolean(outerBg) || paperFallback;
  const canvasDark = outerBg
    ? outerBg.isDark
    : paperFallback
      ? false
      : dark;
  const canvasBg = outerBg
    ? outerBg.css
    : paperFallback
      ? "#ffffff"
      : "transparent";
  const bodyPadding = outerBg
    ? "0"
    : paperFallback
      ? hasOuterPadding || isFullWidthTable
        ? "0"
        : "18px 22px"
      : "0";
  const ink = framed
    ? canvasDark
      ? "#e6ece9"
      : "#1c2422"
    : token("--text-body") || tokens.color;
  const linkColor = framed
    ? canvasDark
      ? token("--accent") || "#34d399"
      : "#0f6e52"
    : token("--accent") || "#34d399";
  const rail = framed
    ? canvasDark
      ? "#2d3835"
      : "#c6d0cc"
    : token("--border-strong");

  frame.classList.toggle("framed", framed);
  frame.style.background = framed ? canvasBg : "";
  const page = `<!doctype html><html><head><meta charset="utf-8">
    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'">
    <style>
      :root{color-scheme:${canvasDark ? "dark" : "light"};scrollbar-width:thin;scrollbar-color:${rail} transparent}
      html{overflow:auto hidden;min-height:100%;background:${canvasBg}}
      body{margin:0;padding:${bodyPadding};min-height:100%;color:${ink};background:${canvasBg};font:14.5px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Helvetica,Arial,sans-serif;overflow-wrap:break-word}
      body>:first-child{margin-top:0}body>:last-child{margin-bottom:0}
      a{color:${linkColor}}
      img{max-width:100%;height:auto}
      pre{white-space:pre-wrap}
      img[data-blocked-src]:not([alt]),img[data-blocked-src][alt=""]{display:none}
      img[data-blocked-src]{display:inline-block;padding:2px 6px;border:1px dashed ${rail};border-radius:4px;font-size:12px;color:${framed && !canvasDark ? "#5c6b66" : "inherit"};opacity:.8}
      blockquote{margin:12px 0;padding:0 0 0 14px;border-left:3px solid ${rail}}
    </style></head><body>${html}</body></html>`;
  frame.srcdoc = $("#mailSize").srcdoc = page;
}
new MutationObserver(renderHTML).observe(document.documentElement, {
  attributes: true,
  attributeFilter: ["data-scheme", "style"],
});
new ResizeObserver(fitHTML).observe(reader);
function showHTML(html) {
  $("#plain").hidden = html;
  $(".htmlWrap").hidden = $("#mailHTML").hidden = !html;
  $("#htmlButton").setAttribute("aria-pressed", String(html));
  $("#plainButton").setAttribute("aria-pressed", String(!html));
  if (html) {
    renderHTML();
  } else {
    updateRemoteBar(0);
  }
}
const tool = (attrs, glyph, label, cls = "", text = label) =>
  `<button type="button" ${attrs} class="tool ${cls}" title="${label}" aria-label="${label}">${icon(glyph)}<span>${text}</span></button>`;
function renderDetail(m, html = !!m.body_html?.trim()) {
  const sender = m.from_name || m.from_addr || "(Unknown sender)";
  const people = (label, list) =>
    list?.length ? `<span><b>${label}</b>${esc(list.join(", "))}</span>` : "";
  const auth = Object.entries(m.auth_results || {})
    .map(
      ([k, v]) =>
        `<span class="badge ${v === "pass" ? "ok" : v === "fail" ? "bad" : ""}">${esc(k.toUpperCase())} · ${esc(v || "unknown")}</span>`,
    )
    .join("");
  reader.innerHTML = `<div class="rTools">
      ${tool('id="back"', "back", "Back to messages", "aux", "Messages")}
      ${tool('id="reply"', "reply", "Reply", "lead")}
      ${tool('id="all"', "reply-all", "Reply all")}
      ${tool('id="forward"', "forward", "Forward")}
      <span class="sep"></span>
      ${tool(`data-flag="is_starred" aria-pressed="${!!m.is_starred}"`, "star", m.is_starred ? "Unstar" : "Star", "aux" + (m.is_starred ? " starred" : ""))}
      ${tool('data-flag="is_archived"', m.is_archived ? "inbox" : "archive", m.is_archived ? "Unarchive" : "Archive", "aux")}
      ${tool('data-flag="is_spam"', m.is_spam ? "inbox" : "spam", m.is_spam ? "Not spam" : "Mark as Spam", "aux", m.is_spam ? "Not spam" : "Spam")}
      ${tool(`data-flag="is_read" ${pendingRead.has(m.id) ? "disabled" : ""}`, m.is_read ? "mail" : "mail-open", m.is_read ? "Mark unread" : "Mark read", "aux")}
      ${tool('data-flag="is_deleted"', m.is_deleted ? "restore" : "trash", m.is_deleted ? "Restore from Trash" : "Move to Trash", "aux", m.is_deleted ? "Restore" : "Trash")}
      ${m.is_deleted ? tool('id="purge"', "trash", "Delete permanently", "aux danger", "Delete forever") : ""}
      <span class="grow"></span>
      ${m.body_html?.trim() ? '<div class="seg" role="group" aria-label="Message format"><button type="button" id="htmlButton">HTML</button><button type="button" id="plainButton">Plain</button></div>' : ""}
    </div>
    <div class="rBody">
    <header class="mailHead">
      <h2>${highlight(m.subject || "(No subject)")}</h2>
      <div class="from">
        <span class="avatar">${esc(initials(sender))}</span>
        <div class="meta">
          <div class="line"><strong>${highlight(sender)}</strong>${m.from_name && m.from_addr ? `<span class="addr">${highlight(m.from_addr)}</span>` : ""}<time datetime="${esc(m.received_at)}">${esc(stamp(m.received_at))}</time></div>
          <div class="rcpt">${people("To", m.to_addrs)}${people("Cc", m.cc_addrs)}${people("Bcc", m.bcc_addrs)}</div>
        </div>
      </div>
      <div class="facts">
        ${accountPill(m)}${auth}${auth || m.folder !== "SENT" ? '<span class="sep"></span>' : ""}
        <form id="labels">
          ${m.labels.map((label, i) => `<button type="button" class="chip" data-label="${i}" aria-label="Remove label ${esc(label)}">${esc(label)}${icon("close")}</button>`).join("")}
          <input placeholder="+ Label" aria-label="New label" required maxlength="80" name="label" autocomplete="off">
        </form>
      </div>
      ${m.attachments?.length ? `<div class="files">${m.attachments.map((a) => `<a class="file" download href="../${path(m.id)}/attachments/${encodeURIComponent(a.id)}" title="Download ${esc(a.filename)}"><span class="ico">${icon(/^image\//.test(a.content_type || "") ? "image" : "file")}</span><span class="name"><b>${esc(a.filename)}</b><small>${size(a.size_bytes)}</small></span>${icon("download")}</a>`).join("")}</div>` : ""}
    </header>
    ${insight(m)}
    <div class="mailBody">
      <div id="remoteBar" class="remoteBar" hidden></div>
      <pre id="plain">${highlight(bodyText(m) || "No plain text available.")}</pre>
      <div class="htmlWrap" hidden>
        <iframe id="mailHTML" title="HTML message" sandbox="allow-popups allow-popups-to-escape-sandbox" referrerpolicy="no-referrer" hidden></iframe>
        <iframe id="mailSize" title="" sandbox="allow-same-origin" referrerpolicy="no-referrer" aria-hidden="true" tabindex="-1"></iframe>
      </div>
    </div>
    </div>`;
  $("#mailSize").onload = () => {
    fitHTML();
    const imgs = $("#mailSize")?.contentDocument?.images || [];
    for (const img of imgs) {
      if (!img.complete) img.addEventListener("load", fitHTML, { once: true });
    }
    setTimeout(fitHTML, 90);
  };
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
    if (!label || m.labels.includes(label)) return;
    await updateMessage(m, { labels: [...m.labels, label] });
    $("#labels input")?.focus();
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
// m is the open message or its row in the list; both copies stay in step.
async function updateMessage(m, patch) {
  await api(path(m.id), "PATCH", patch);
  const open = selected?.id === m.id ? selected : null;
  for (const copy of [m, open, messages.find((item) => item.id === m.id)])
    if (copy) Object.assign(copy, patch);
  const leavesView =
    "is_deleted" in patch ||
    "is_spam" in patch ||
    ("is_archived" in patch && !activeLabel) ||
    (!activeLabel && view === "starred" && patch.is_starred === false) ||
    (activeLabel && "labels" in patch && !(patch.labels || []).includes(activeLabel));
  if (open) {
    if (leavesView || patch.is_read === false) closeReader();
    else renderDetail(open, !$("#mailHTML").hidden);
  }
  if (leavesView || "is_read" in patch) await refresh();
  else {
    rows();
    if ("labels" in patch) await loadLabels();
  }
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
  $("#list .current")?.scrollIntoView({ block: "nearest" });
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
  if (!id) return;
  if (e.target.closest("[data-star]")) {
    const row = messages.find((m) => m.id === id);
    return updateMessage(row, { is_starred: !row.is_starred });
  }
  await openMessage(id);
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
    s: '#reader [data-flag="is_starred"]',
    c: "#compose",
    "?": "#help",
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
$("#help").onclick = () => $("#shortcuts").showModal();
if (accountSortSelect) {
  accountSortSelect.onchange = run(async () => {
    const next = accountSortSelect.value;
    accountSortPref = SORT_MODES.has(next) ? next : "";
    saveDraft(ACCOUNT_SORT_KEY, accountSortPref);
    const hadGroup = Boolean(filterGroup);
    filterGroup = null;
    renderAccounts();
    if (hadGroup) {
      clearReader();
      await loadMessages();
    }
  });
}
$("#filters").onclick = run(async (e) => {
  const b = e.target.closest("button");
  if (!b) return;
  if (b.dataset.toggleGroup) {
    const key = b.dataset.toggleGroup;
    if (collapsedGroups.has(key)) collapsedGroups.delete(key);
    else collapsedGroups.add(key);
    saveCollapsedGroups();
    renderAccounts();
    return;
  }
  if (b.dataset.group) {
    const mode = effectiveAccountSort();
    const { buckets } = buildAccountBuckets(mode, duplicateLabelSet());
    const match = buckets.find((g) => g.key === b.dataset.group);
    if (!match) return;
    filter = "";
    filterGroup = { key: match.key, label: match.label, ids: match.ids };
    clearReader();
    renderAccounts();
    await Promise.all([loadLabels(), loadMessages()]);
    return;
  }
  if (!("id" in b.dataset)) return;
  filter = b.dataset.id;
  filterGroup = null;
  clearReader();
  renderAccounts();
  await Promise.all([loadLabels(), loadMessages()]);
});
$("#folders").onclick = run(async (e) => {
  const b = e.target.closest("button");
  if (!b) return;
  activeLabel = "";
  view = b.dataset.view;
  clearReader();
  renderFolders();
  renderLabelsNav();
  await loadMessages();
});
$("#labelsNav").onclick = run(async (e) => {
  const b = e.target.closest("button[data-label-view]");
  if (!b) return;
  activeLabel = b.dataset.labelView;
  clearReader();
  renderFolders();
  renderLabelsNav();
  await loadMessages();
});
let debounce;
search.oninput = () => {
  $("#clearSearch").hidden = !search.value;
  clearTimeout(debounce);
  debounce = setTimeout(
    run(() => {
      clearReader();
      return loadMessages();
    }),
    220,
  );
};
$("#clearSearch").onclick = () => {
  search.value = "";
  search.oninput();
  search.focus();
};
$(".search").onclick = (e) => {
  if (e.target === e.currentTarget) search.focus();
};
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
  await Promise.all([loadLabels(), loadMessages()]);
  if (deepItem) {
    const id = deepItem;
    deepItem = null;
    if (!selected) await openMessage(id);
  }
}
for (const button of [$("#refresh"), $("#refreshSettings")])
  button.onclick = run(async () => {
    button.classList.add("spin");
    try {
      // Long enough to read as feedback even when the reload is instant.
      await Promise.all([refresh(), new Promise((r) => setTimeout(r, 450))]);
    } finally {
      button.classList.remove("spin");
    }
  });
if (settings) {
  $("main").classList.add("narrow");
  $("#settings").hidden = false;
} else {
  $("#inbox").hidden = false;
  renderFolders();
  clearReader();

  // Live inbox updates: refresh immediately on Core WebSocket mail.* events
  // forwarded by ModuleFrame, plus a visibility-aware fallback poll.
  let liveTimer = 0;
  let liveBusy = false;
  async function liveRefresh() {
    if (
      liveBusy ||
      document.hidden ||
      composer.open ||
      opening ||
      search.value.trim() ||
      messages.length > 50
    ) {
      return;
    }
    liveBusy = true;
    try {
      const listEl = $("#list");
      const scrollTop = listEl ? listEl.scrollTop : 0;
      const aData = await api("accounts");
      accounts = aData.accounts || [];
      renderAccounts();
      await Promise.all([loadLabels(), loadMessages()]);
      if (listEl) listEl.scrollTop = scrollTop;
    } catch {
      /* ignore transient background refresh errors */
    } finally {
      liveBusy = false;
    }
  }
  const scheduleLiveRefresh = () => {
    clearTimeout(liveTimer);
    liveTimer = setTimeout(liveRefresh, 350);
  };
  window.addEventListener("message", (event) => {
    if (
      event.source !== window.parent ||
      event.origin !== window.location.origin ||
      event.data?.type !== "homecore:event"
    ) {
      return;
    }
    if (
      typeof event.data.event === "string" &&
      event.data.event.startsWith("mail.")
    ) {
      scheduleLiveRefresh();
    }
  });
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) scheduleLiveRefresh();
  });
  window.addEventListener("focus", scheduleLiveRefresh);
  setInterval(liveRefresh, 15000);
}
run(() => refresh())();
