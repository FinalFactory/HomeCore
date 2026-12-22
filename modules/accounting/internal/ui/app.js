import { $, api, esc as h, fields, notice, run } from "./skin.js";
const today = new Date().toLocaleDateString("sv-SE"),
  query = new URLSearchParams(location.search);
const pages = {
  home: "Übersicht",
  book: "Buchungen & Belege",
  reports: "Steuerberichte",
  inv: "Ausgangsrechnungen",
  settings: "Einstellungen & GoBD",
};
const tabs = ["EÜR", "UStVA", "ZM", "OSS", "AVEÜR"];
let year = Math.min(2026, Number(today.slice(0, 4))),
  view = query.get("view") || "home",
  sel = query.get("id"),
  tab = tabs[0],
  quarter = 0,
  state,
  rows;
const euro = (v) => {
  const n = BigInt(v || 0),
    a = n < 0n ? -n : n;
  return (
    (n < 0n ? "−" : "") +
    (a / 100n).toLocaleString("de-DE") +
    "," +
    (a % 100n).toString().padStart(2, "0") +
    " €"
  );
};
const cents = (v) => {
  if (!/^\d{1,11}([.,]\d{1,2})?$/.test(v))
    throw Error("Betrag mit maximal zwei Nachkommastellen eingeben");
  let [a, b = ""] = v.split(/[.,]/);
  return Number(a + b.padEnd(2, "0"));
};
const value = (n) => euro(n).replaceAll(".", "").replace(" €", "");
const btn = (label, action, id = "", cls = "") =>
  `<button type="button" class="${cls}" data-action="${action}" data-id="${h(id)}">${h(label)}</button>`;
const input = (name, label, v = "", type = "text", extra = "") =>
  `<label>${label}<input name="${name}" type="${type}" value="${h(v)}" ${extra}></label>`;
const check = (name, label, on) =>
  `<label class="row"><input type="checkbox" name="${name}" ${on ? "checked" : ""}>${label}</label>`;
const select = (name, label, opts, v) =>
  `<label>${label}<select name="${name}">${opts
    .map((o) => {
      const [key, text] = Array.isArray(o) ? o : [o, o];
      return `<option value="${h(key)}" ${key == v ? "selected" : ""}>${h(text)}</option>`;
    })
    .join("")}</select></label>`;
const submit = (label) => `<button class="primary">${label}</button>`;
const card = (title, body, cls = "") =>
  `<section class="card stack ${cls}"><h2>${title}</h2>${body}</section>`;
const list = (items, draw) =>
  items.map(draw).join("") || '<p class="empty">Keine Einträge</p>';
const entity = (id) => state.entities.find((x) => x.id === id);
const booking = (id) => state.bookings.find((x) => x.id === id);
const parties = () =>
  state.entities.map((x) => [x.id, x.name + " · " + x.country]);
const badge = () =>
  state.regime === "kleinunternehmer"
    ? "Kleinunternehmer § 19 UStG"
    : "Regelbesteuerung";
const period = () => [
  year,
  ...[1, 2, 3, 4].map((q) => year + "-Q" + q),
  ...Array.from(
    { length: 12 },
    (_, i) => year + "-" + String(i + 1).padStart(2, "0"),
  ),
];
const meter = (label, v, max) =>
  `<div><div class="row between"><small>${label}</small><b>${euro(v)} / ${euro(max)}</b></div><progress value="${Math.max(0, v)}" max="${max}"></progress></div>`;
const bline = (b) =>
  `<div class="line"><div>${h(b.description)}<br><small>${h(b.payment_date)} · ${h(b.tax_rule)} · ${h(b.entry_type)}</small></div><b>${euro(b.gross_cents)}</b>${btn("Öffnen", "pick", b.id)}</div>`;
function home() {
  const m = state.meter,
    drafts = state.bookings.filter((b) => b.entry_type === "draft");
  const sum = (keys) =>
    rows
      .filter((r) => r.Tab === "EÜR" && keys.includes(r.Code))
      .reduce((n, r) => n + BigInt(r.Cents), 0n);
  const inc = sum(["111", "112", "140", "103"]),
    exp = sum(["183", "185", "186", "130", "132"]);
  return `<div class="grid">${card("Umsatzgrenzen · " + year, `<div class="row between"><div><small>Inland · § 19</small><div class="big">${euro(m.Domestic)}</div></div><div><small>Netto weltweit</small><div class="big">${euro(m.Total)}</div></div></div>${meter(m.Founding ? "Gründungsjahr" : "Grenze für das Folgejahr", m.Domestic, 2500000)}${meter("Laufendes Jahr", m.Domestic, 10000000)}<small>Vorjahr · ${euro(m.Prior)} · Bereits der Umsatz über der geltenden Jahresgrenze wird steuerpflichtig.</small>`)}
 ${card("KI-Audit der Buchführung", `<h3>✧ Zwei-Stufen-Prüfung</h3><p class="muted">Lokale Regeln laufen automatisch. Der Chat erhält pseudonymisierte Daten erst nach Ihrer Freigabe.</p>${select("period", "Zeitraum", period(), year)}${btn("KI-Audit im Chat starten", "chat", "", "primary")}`, "ai")}</div>
 <div class="kpis">${[
   ["Betriebseinnahmen", inc],
   ["Betriebsausgaben", exp],
   ["Vorläufiger Gewinn", inc - exp],
   ["USt-Zahllast", rows.find((r) => r.Code === "83")?.Cents],
 ]
   .map(
     ([k, v]) =>
       `<div class="card"><small>${k}</small><div class="big">${euro(v)}</div></div>`,
   )
   .join("")}</div>
 ${card("Offene Vorgänge", `<div class="row">${btn(drafts.length + " Entwürfe", "go", "book")}${btn("Jetzt prüfen", "post", "audit")}</div>${list(state.findings, (f) => `<div class="line"><div class="${f.severity === "critical" ? "danger" : "warn"}">${h(f.title)}<p>${h(f.explanation)} ${h(f.suggested_fix)}</p></div>${f.booking_id ? btn("Prüfen", "pick", f.booking_id) : ""}</div>`)}${drafts.slice(0, 5).map(bline).join("")}`)}`;
}
function book() {
  const b = booking(sel) || {},
    editing = b.id && b.entry_type !== "draft";
  return `<div class="row">${btn("+ Buchung", "pick")}${btn("Finance abgleichen", "post", "sync")}${btn("Storno-Verlauf", "history")}${btn("+ Geschäftspartner", "profile")}<label>Beleg / E-Rechnung<input type="file" id="upload" accept=".xml,.pdf,image/*"></label></div>
 <div class="split">${card(
   "Posteingang & Journal",
   list(
     state.bookings.filter((b) => b.active),
     (x) =>
       btn(
         (x.journal_seq ? "#" + x.journal_seq : "Entwurf") +
           " · " +
           x.description +
           " · " +
           euro(x.gross_cents),
         "pick",
         x.id,
         x.id === sel ? "selected" : "",
       ),
   ),
   "list",
 )}
 ${card(
   editing ? "Buchung korrigieren" : "Buchung erfassen",
   `<form id="booking"><div class="pair">
 ${select(
   "direction",
   "Art",
   [
     ["income", "Einnahme"],
     ["expense", "Ausgabe"],
     ["privateinlage", "Privateinlage"],
     ["privatentnahme", "Privatentnahme"],
     ["vat_payment", "USt-Zahlung"],
   ],
   b.direction || "expense",
 )}
 ${select(
   "category_code",
   "Ausgabenart",
   [
     ["expense", "Betriebsausgabe"],
     ["service", "Dienstleistung / SaaS · § 13b"],
     ["equipment", "Ausstattung"],
     ["fee", "Provision"],
   ],
   b.category_code,
 )}
 ${input("description", "Buchungstext", b.description, "text", "required")}${input("invoice_number", "Rechnungsnummer", b.invoice_number)}
 ${select("entity_id", "Geschäftspartner", [["", "Ohne Zuordnung"], ...parties()], b.entity_id)}
 ${select("document_id", "Beleg", [["", "Ohne Beleg"], ...state.documents.map((d) => [d.id, d.original_filename])], b.document_id)}
 ${input("payment_date", "Zahlung", b.payment_date || today, "date", "required")}${input("invoice_date", "Rechnung", b.invoice_date || today, "date", "required")}${input("service_date", "Leistung", b.service_date || today, "date", "required")}
 ${input("net_cents", "Netto / Auszahlung in EUR", value((b.net_cents || 0) - (b.journal_seq && b.direction === "income" && entity(b.entity_id)?.mor_mode === "gross_plus_fee" ? b.platform_fee_cents : 0)), "text", 'inputmode="decimal" required')}${select("rate", "Steuersatz (%)", [19, 7, 0], b.rate ?? 19)}
 ${input("platform_fee_cents", "Plattformgebühr in EUR", value(b.platform_fee_cents))}</div>
 <p class="warn" id="hint"></p>${b.original_currency && b.original_currency !== "EUR" ? `<small>Originalbetrag · ${h(b.original_amount_cents)} Cent ${h(b.original_currency)} · Kurs ${h(b.fx_rate)}</small>` : ""}${check("recurring", "Wiederkehrend · 10-Tage-Regel prüfen", b.recurring)}
 ${b.document_id ? `<a href="../documents/${b.document_id}">Originalbeleg laden</a>` : ""}
 ${editing ? input("correction_reason", "Stornogrund", "", "text", "required") : ""}
 ${submit(editing ? "Storno und Ersatz buchen" : "Verbindlich buchen")}</form>`,
 )}</div>`;
}
function hint() {
  const f = $("#booking");
  if (!f) return;
  const a = fields(f),
    e = entity(a.entity_id);
  const rc =
    e &&
    e.country !== "DE" &&
    e.kind !== "b2c_private" &&
    a.direction === "expense" &&
    ["service", "fee"].includes(a.category_code);
  const b = booking(sel);
  $("#hint").textContent =
    (rc
      ? "§ 13b · 19 % Umsatzsteuer. Als Kleinunternehmer kein Vorsteuerabzug. "
      : "") +
    (b
      ? "USt " +
        euro(b.vat_cents) +
        " · Vorsteuer " +
        euro(b.vorsteuer_cents) +
        " · EÜR " +
        b.euer_tax_year
      : "");
}
function reports() {
  return `<nav>${tabs.map((k) => btn(k === "EÜR" ? "Anlage EÜR · Buhl Steuer" : k, "tab", k, k === tab ? "selected" : "")).join("")}</nav>
 ${
   ["ZM", "OSS", "UStVA"].includes(tab)
     ? select(
         "quarter",
         "Zeitraum",
         [
           [0, "Ganzes Jahr"],
           [1, "Q1"],
           [2, "Q2"],
           [3, "Q3"],
           [4, "Q4"],
         ],
         quarter,
       )
     : ""
 }
 ${tab === "OSS" ? meter("EU B2C", state.meter.OSS, 1000000) : ""}
 ${card(
   tab + " · " + year,
   list(
     rows.filter((r) => r.Tab === tab),
     (r) =>
       `<div><div class="line"><div><span class="badge accent">${/^\d+$/.test(r.Code) ? "Kz " : ""}${h(r.Code)}</span> ${h(r.Label)}</div><b>${euro(r.Cents)}</b>${btn("Kopieren", "copy", value(r.Cents))}</div><details><summary>${r.Bookings.length} Buchungen</summary>${r.Bookings.map(booking).filter(Boolean).map(bline).join("")}</details></div>`,
   ),
 )}
 ${
   tab === "AVEÜR"
     ? card(
         "Anlage erfassen",
         `<form id="assets">${select(
           "purchase_booking_id",
           "Anschaffung",
           state.bookings
             .filter(
               (b) => b.active && b.journal_seq && b.direction === "expense",
             )
             .map((b) => [b.id, b.description]),
         )}${input("name", "Anlage", "", "text", "required")}${select(
           "method",
           "Abschreibung",
           [
             ["gwg_instant", "GWG bis 800 € netto"],
             ["digital_1y", "Digital · 1 Jahr"],
             ["linear_afa", "Linear"],
           ],
         )}${input("useful_life_months", "Nutzungsdauer in Monaten", 36, "number")}${submit("Eintragen")}</form>`,
       )
     : ""
 }`;
}
const invoiceLine = () =>
  `<div class="pair item">${input("name", "Leistung", "", "text", "required")}${input("amount", "Netto in EUR", "", "text", "required")}${select("rate", "USt (%)", [19, 7, 0])}</div>`;
function invoices() {
  const i = state.invoices.find((x) => x.id === sel);
  return `<div>${btn("+ Rechnung", "invoice", "", "primary")}</div><div class="split">
 ${card(
   "Ausgangsrechnungen",
   list(state.invoices, (x) =>
     btn(
       (x.invoice_number || "Entwurf") +
         " · " +
         (x.buyer_name || entity(x.entity_id)?.name) +
         " · " +
         x.status,
       "invoice",
       x.id,
       x.id === sel ? "selected" : "",
     ),
   ),
   "list",
 )}
 ${i ? card(h(i.invoice_number || "Entwurf"), `<p>${h(i.buyer_name || entity(i.entity_id)?.name)} · ${h(i.service_date)}</p>${i.lines_json.map((l) => `<div class="line">${h(l.name)} <b>${euro(l.net_cents)}</b></div>`).join("")}<div class="row">${i.status === "draft" ? btn("Finalisieren", "issue", i.id, "primary") : `<a href="../documents/${i.zugferd_doc_id}">ZUGFeRD PDF</a><a href="../documents/${i.xrechnung_doc_id}">XRechnung XML</a>${i.status === "issued" ? btn(i.sent_via_mail_at ? "Erneut senden" : "Per Mail senden", "send", i.id) + (i.cancels_invoice_id ? "" : btn("Stornieren", "cancel", i.id)) : ""}<iframe title="Rechnung" src="../documents/${i.zugferd_doc_id}?preview"></iframe>`}</div>`) : card("Neue Rechnung", `<form id="invoices">${select("entity_id", "Empfänger", parties())}${input("service_date", "Leistungsdatum", today, "date", "required")}${input("due_date", "Fälligkeit", today, "date", "required")}${input("leitweg_id", "Leitweg-ID / Referenz")}<div id="lines" class="stack">${invoiceLine()}</div>${btn("+ Position", "addline")}${submit("Entwurf speichern")}</form>`)}
 </div>`;
}
function modal(title, body) {
  $("#drawer").innerHTML =
    `<div class="stack"><div class="row between"><h2>${title}</h2><button data-close>Schließen</button></div>${body}</div>`;
  $("#drawer").showModal();
}
function profile(e = {}) {
  modal(
    "Geschäftspartner",
    `<form id="entities">${input("id", "", e.id, "hidden")}${input("name", "Name", e.name, "text", "required")}${select("kind", "Typ", ["b2b_company", "b2c_private", "mor_platform", "tax_authority", "owner_private"], e.kind)}${input("country", "Länderkürzel", e.country || "DE", "text", 'pattern="[A-Z]{2}" required')}${input("email", "E-Mail", e.email, "email")}${input("vat_id", "USt-IdNr.", e.vat_id)}${input("iban", "IBAN", e.iban)}${["street", "postcode", "city"].map((k, j) => input(k, ["Straße", "PLZ", "Ort"][j], e.address_json?.[k])).join("")}${select("mor_mode", "Abrechnung", ["none", "gross_plus_fee", "net_wholesale"], e.mor_mode)}${check("w8ben", "W-8BEN liegt vor", e.w8ben)}${submit("Speichern")}</form>`,
  );
}
function settings() {
  const a = state.settings[0];
  return `<div class="pair">${card("Steuerregime", `${check("regular", "Regelbesteuerung aktiv", state.regime === "regelbesteuerung")}${list(state.regimes, (x) => `<div class="line">${h(x.effective_from)} · ${h(x.regime)} · ${h(x.taxation_method)}</div>`)}`)}
 ${card("Festschreibung & Integrität", `<form id="locks">${select("period", "Zeitraum", period(), year)}${submit("Unwiderruflich festschreiben")}</form>${btn("SHA-256 prüfen", "verify")}<p id="hash"></p>${state.locks.map((l) => `<small>${h(l.period_key)} · ${l.booking_count} Buchungen</small>`).join("")}`)}</div>
 ${card(
   "Unternehmen",
   `<form id="settings"><div class="pair">${Object.entries({
     business_name: "Unternehmen",
     owner_name: "Inhaber",
     address: "Straße",
     postcode: "PLZ",
     city: "Ort",
     email: "E-Mail",
     phone: "Telefon",
     steuernummer: "Steuernummer",
     ust_idnr: "USt-IdNr.",
     iban_business: "IBAN",
     mail_account_id: "Mail-Konto-ID",
     founding_date: "Gründung",
   })
     .map(([k, l]) =>
       input(k, l, a[k], k === "founding_date" ? "date" : "text"),
     )
     .join(
       "",
     )}${select("skr_chart", "Kontenrahmen", ["SKR03", "SKR04"], a.skr_chart)}</div>${btn("Mail-Konto wählen", "accounts")}${submit("Stammdaten speichern")}</form>`,
 )}
 ${card("Geschäftspartner & MoR-Profile", btn("+ Profil", "profile") + list(state.entities, (e) => `<div class="line"><div>${h(e.name)} · ${h(e.country)} · ${h(e.mor_mode)}</div>${btn("Bearbeiten", "profile", e.id)}</div>`))}
 ${card("GoBD-Export", `<div class="row"><a class="button" href="../export/z3?year=${year}">Z3 ZIP · ${year}</a><a href="../verfahrensdokumentation?format=html" target="_blank" rel="noopener">Verfahrensdokumentation ansehen</a><a href="../verfahrensdokumentation?format=md">Markdown laden</a></div>`)}`;
}
function render() {
  if (!state.settings) {
    $("#app").innerHTML =
      `<div id="gate" class="card stack"><h1>Buchhaltung einrichten</h1><p>${h(state.disclaimer)}</p>${btn("Gelesen und verstanden", "post", "acknowledge", "primary")}</div>`;
    return;
  }
  $("#app").innerHTML =
    `<header><div class="brand"><svg class="logo" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M2 9V7L12 2l10 5v2zM5 11v7m5-7v7m4-7v7m5-7v7M2 21h20"/></svg><div><h1>Accounting</h1><small>${h(state.settings[0].business_name)} · EÜR ${year}</small></div></div>${btn(badge(), "go", "settings", "badge accent")}${select("year", "Jahr", [2025, 2026], year)}</header>
 <nav>${Object.entries(pages)
   .map(([k, v]) => btn(v, "go", k, k === view ? "selected" : ""))
   .join("")}</nav>
 ${({ home, book, reports, inv: invoices, settings }[view] || home)()}<footer><small>${h(state.disclaimer)}</small></footer>`;
  hint();
  $("nav .selected")?.scrollIntoView({ block: "nearest", inline: "nearest" });
}
async function load() {
  state = await api("state?year=" + year);
  rows = state.settings
    ? await api("reports?year=" + year + "&quarter=" + quarter)
    : [];
  render();
}
const post = (path, o = {}) => api(path, "POST", o);
document.addEventListener("click", (event) => {
  if (event.target.closest("[data-action]"))
    run(async (event) => {
      const el = event.target.closest("[data-action]");
      if (!el || el.disabled) return;
      const { action: a, id } = el.dataset;
      switch (a) {
        case "go":
          view = id;
          sel = null;
          quarter = 0;
          return load();
        case "pick":
          sel = booking(id)?.settlement_id || id;
          view = "book";
          $("#drawer").close();
          break;
        case "tab":
          tab = id;
          quarter = 0;
          return load();
        case "invoice":
          sel = id;
          break;
        case "chat":
          return window.parent.postMessage(
            {
              type: "homecore:open-assistant",
              prompt:
                "Mach ein Audit für meine Buchführung (" +
                $("[name=period]").value +
                ")",
            },
            "*",
          );
        case "post":
          await post(id + "?year=" + year);
          return load();
        case "accounts": {
          const { accounts } = await api("mail/accounts");
          const field = $("[name=mail_account_id]");
          field.closest("label").outerHTML = select(
            "mail_account_id",
            "Absender",
            accounts.map((a) => [a.id, a.email_address]),
            field.value,
          );
          return;
        }
        case "profile":
          return profile(entity(id));
        case "history":
          return modal(
            "Buchungshistorie / Storno-Verlauf",
            state.bookings
              .filter((x) => x.journal_seq)
              .map(
                (x) =>
                  bline(x) +
                  `<small>#${x.journal_seq} · ${h(x.correction_reason)} ${h(x.reverses_booking_id || x.supersedes_booking_id)}</small>`,
              )
              .join(""),
          );
        case "copy":
          await navigator.clipboard.writeText(id);
          return notice("Betrag kopiert");
        case "addline":
          return $("#lines").insertAdjacentHTML("beforeend", invoiceLine());
        case "verify": {
          const result = await api("integrity/verify");
          $("#hash").textContent = result.valid
            ? "Kette intakt · " + result.hash
            : "Fehler in Kette oder Archiv";
          $("#hash").className = result.valid ? "accent" : "danger";
          return;
        }
        case "issue":
        case "send":
        case "cancel":
          if (confirm(el.textContent + "?")) {
            el.disabled = true;
            try {
              const result = await post("invoices/" + id + "/" + a);
              sel = result.invoice_id || id;
              await load();
            } finally {
              el.disabled = false;
            }
          }
          return;
      }
      render();
    })(event);
});
document.addEventListener(
  "change",
  run(async ({ target: t }) => {
    if (t.name === "year") {
      year = Number(t.value);
      return load();
    }
    if (t.name === "quarter") {
      quarter = Number(t.value);
      return load();
    }
    if (t.id === "upload" && t.files.length) {
      const file = t.files[0];
      const res = await fetch(
        "../documents?name=" + encodeURIComponent(file.name),
        { method: "POST", body: file },
      );
      if (!res.ok) throw Error(await res.text());
      const doc = await res.json();
      await load();
      sel = state.bookings.find((b) => b.document_id === doc)?.id;
      render();
    }
    if (t.name === "regular") {
      const next = t.checked;
      t.checked = !next;
      modal(
        "Steuerwechsel bestätigen",
        `<form id="regimes">${input("regime", "Regime", next ? "regelbesteuerung" : "kleinunternehmer", "text", "readonly")}${input("effective_from", "Wirksam ab", state.meter.Domestic > (state.meter.Founding ? 2500000 : 10000000) ? today : Number(today.slice(0, 4)) + 1 + "-01-01", "date", "required")}${select("taxation_method", "Besteuerung", ["ist", "soll"])}${select("ustva_frequency", "Voranmeldung", ["monthly", "quarterly", "annual", "none"])}${input("ust_idnr", "USt-IdNr.", state.settings[0].ust_idnr)}${submit("Wechsel eintragen")}</form>`,
      );
    }
    hint();
  }),
);
document.addEventListener(
  "submit",
  run(async ({ target: f }) => {
    let data = fields(f),
      path = f.id;
    if (path === "booking") {
      const b = booking(sel);
      path = "bookings";
      if (b?.id) {
        if (b.entry_type === "draft") data.id = b.id;
        else path += "/" + b.id + "/correct";
      }
      data.rate = Number(data.rate);
      data.net_cents = cents(data.net_cents);
      data.platform_fee_cents = cents(data.platform_fee_cents);
      data.recurring = !!data.recurring;
    }
    if (path === "entities") {
      data.address_json = {
        street: data.street,
        postcode: data.postcode,
        city: data.city,
      };
      data.w8ben = !!data.w8ben;
    }
    if (path === "assets")
      data.useful_life_months = Number(data.useful_life_months);
    if (path === "locks" && !confirm("Zeitraum endgültig sperren?")) return;
    if (path === "invoices") {
      data = {
        entity_id: data.entity_id,
        service_date: data.service_date,
        due_date: data.due_date,
        leitweg_id: data.leitweg_id,
        lines: [...f.querySelectorAll(".item")].map((x) => ({
          name: x.querySelector("[name=name]").value,
          rate: Number(x.querySelector("[name=rate]").value),
          net_cents: cents(x.querySelector("[name=amount]").value),
        })),
      };
    }
    const result = await post(path, data);
    sel = path === "invoices" ? result : result.id;
    $("#drawer").close();
    await load();
    notice("Gespeichert");
  }),
);
run(load)();
