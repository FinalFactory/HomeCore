import { $, api, esc, settings, run, notice, fields, stamp } from "./skin.js";
const form = $("form"),
  f = form.elements;
const day = (d, n = 0) =>
  new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
const date = (d) =>
  d.toLocaleDateString(undefined, {
    day: "numeric",
    month: "short",
    year: "numeric",
  });
const clock = (d) =>
  new Date(d).toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
const local = (d) =>
  new Date(+d - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
let focusDate = day(new Date()),
  mode = "Month",
  events = [],
  calendars = [],
  current,
  version = 0;
const belongs = (e, d) =>
  Date.parse(e.start_iso) < day(d, 1) && Date.parse(e.end_iso) > d;
const name = (e) => calendars.find((c) => c.id === e.calendar_id)?.name || "";
function list() {
  const agenda = mode === "Agenda";
  $("#caption").textContent = agenda ? "Agenda" : date(focusDate);
  const items = events.filter((e) => agenda || belongs(e, focusDate));
  $("#list").innerHTML =
    items
      .map(
        (e) =>
          `<button class="event" data-event="${esc(e.id)}"><span class="accent">${esc(agenda ? stamp(e.start_iso) : clock(e.start_iso))}</span><strong>${esc(e.title)}</strong><small>${esc(e.location || name(e))}</small></button>`,
      )
      .join("") || '<p class="muted">No events scheduled.</p>';
}
function draw(start, count) {
  const grid = $("#grid");
  grid.hidden = mode === "Agenda";
  grid.className = mode.toLowerCase();
  grid.replaceChildren();
  if (!grid.hidden) {
    for (let i = 0; i < 7; i++) {
      const heading = document.createElement("small");
      heading.textContent = day(start, i).toLocaleDateString(undefined, {
        weekday: "short",
      });
      grid.append(heading);
    }
    for (let i = 0; i < count; i++) {
      const d = day(start, i),
        cell = document.createElement("button");
      const items = events.filter((e) => belongs(e, d));
      cell.classList.toggle(
        "outside",
        mode === "Month" && d.getMonth() !== focusDate.getMonth(),
      );
      cell.setAttribute("aria-pressed", +d === +focusDate);
      cell.setAttribute(
        "aria-label",
        date(d) + " · " + items.length + " events",
      );
      cell.innerHTML =
        `<span class="${+d === +day(new Date()) ? "now" : ""}">${d.getDate()}</span>` +
        items
          .slice(0, mode === "Week" ? 8 : 2)
          .map(
            (e) =>
              `<span class="chip">${esc(clock(e.start_iso) + " " + e.title)}</span>`,
          )
          .join("") +
        (items.length > (mode === "Week" ? 8 : 2)
          ? "<small>More…</small>"
          : "");
      cell.onclick = run(() => {
        const changeMonth = mode === "Month" && d.getMonth() !== focusDate.getMonth();
        focusDate = d;
        if (changeMonth) return load();
        draw(start, count);
      });
      grid.append(cell);
    }
  }
  list();
}
async function load() {
  const seq = ++version;
  const month = mode === "Month",
    week = mode === "Week";
  const first = month
    ? new Date(focusDate.getFullYear(), focusDate.getMonth(), 1)
    : focusDate;
  const start =
    mode === "Agenda" ? first : day(first, -((first.getDay() + 6) % 7));
  const count = month ? 42 : week ? 7 : 30;
  const { events: rows } = await api(
    "events?" +
      new URLSearchParams({
        from: start.toISOString(),
        to: day(start, count).toISOString(),
      }),
  );
  if (seq !== version) return;
  events = rows;
  $("#period").textContent = month
    ? first.toLocaleDateString(undefined, { month: "long", year: "numeric" })
    : date(start) + " – " + date(day(start, count - 1));
  for (const b of document.querySelectorAll("#modes button"))
    b.setAttribute("aria-pressed", b.textContent === mode);
  draw(start, count);
}
for (const b of document.querySelectorAll("#modes button"))
  b.onclick = run(() => {
    mode = b.textContent;
    return load();
  });
function shift(n) {
  focusDate =
    mode === "Month"
      ? new Date(focusDate.getFullYear(), focusDate.getMonth() + n, 1)
      : day(focusDate, n * (mode === "Week" ? 7 : 30));
  return load();
}
$("#prev").onclick = run(() => shift(-1));
$("#next").onclick = run(() => shift(1));
$("#today").onclick = run(() => {
  focusDate = day(new Date());
  return load();
});
$("#list").onclick = (event) => {
  const id = event.target.closest("[data-event]")?.dataset.event;
  const e = events.find((e) => e.id === id);
  if (!e) return;
  current = e;
  $("#info").innerHTML =
    `<h1>${esc(e.title)}</h1><strong class="accent">${esc(name(e))}</strong><p>${esc(stamp(e.start_iso))} – ${esc(stamp(e.end_iso))}</p><p>${esc(e.location)}</p><pre>${esc(e.description)}</pre>`;
  $("#detail").showModal();
};
$("#remove").onclick = run(async () => {
  if (!confirm("Delete this event?")) return;
  await api("events/" + encodeURIComponent(current.id), "DELETE");
  $("#detail").close();
  await load();
});
$("#add").onclick = () => {
  form.reset();
  const d = day(focusDate);
  d.setHours(9);
  f.start_iso.value = local(d);
  d.setHours(10);
  f.end_iso.value = local(d);
  $("#editor").showModal();
};
form.onsubmit = run(async () => {
  const data = fields(form);
  const start = new Date(data.start_iso),
    end = new Date(data.end_iso);
  if (end <= start) throw Error("Choose an end after the start.");
  await api("events", "POST", {
    ...data,
    start_iso: start.toISOString(),
    end_iso: end.toISOString(),
  });
  $("#editor").close();
  focusDate = day(start);
  await load();
});
run(async () => {
  calendars = (await api("calendars")).calendars;
  if (settings) {
    $("main").classList.add("narrow");
    $("#settings").hidden = false;
    $("#calendars").innerHTML = calendars
      .map((c) => `<span class="badge">${esc(c.name)}</span>`)
      .join("");
    $("#feed").value = $("a").href;
    $("#copy").onclick = run(async () => {
      await navigator.clipboard.writeText($("#feed").value);
      notice("URL copied");
    });
    const widget = await api("widget");
    $("#stats").innerHTML = widget.metrics
      .map(
        (m) =>
          `<div><h1 class="accent">${esc(m.value)}</h1>${esc(m.label)}</div>`,
      )
      .join("");
    return;
  }
  for (const c of calendars) f.calendar_id.add(new Option(c.name, c.id));
  $("#schedule").hidden = $("#add").hidden = false;
  await load();
})();
