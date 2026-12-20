// Run with node --test internal/ui/app.test.cjs, Playwright on NODE_PATH and Chrome installed.
// All API responses are synthetic. No external servers or live accounts are used.
const { chromium } = require("playwright");
const { test, before, after } = require("node:test");
const assert = require("node:assert/strict");
const path = require("node:path");
let browser;

before(async () => {
  browser = await chromium.launch({
    channel: process.env.CHROME_CHANNEL || "chrome",
  });
});
after(async () => {
  await browser?.close();
});

async function fixture(t, view = "", extra = []) {
  const page = await browser.newPage({
    viewport: { width: 1250, height: 840 },
  });
  page.setDefaultTimeout(5000);
  const fail = [],
    posts = [];
  page.on("pageerror", (e) => fail.push(e.message));
  t.after(async () => {
    await page.close();
    assert.deepEqual(fail, []);
  });
  const accounts = ["a", "b"].map((id) => ({
    id,
    label: id,
    email_address: id + "@example.org",
    color: "#008844",
    provider_id: "local",
    sync_mode: "pull_only",
    unread_count: id === "b" ? 1 : 0,
    enabled: true,
  }));
  const providers = [
    {
      id: "local",
      name: "Local",
      username_mode: "email",
      default_sync_mode: "pull_only",
      imap_host: "imap.example.org",
      smtp_host: "smtp.example.org",
      imap_port: 993,
      smtp_port: 465,
    },
  ];
  const rules = [];
  const messages = ["one", "two"].map((id) => ({
    id,
    account_id: "b",
    account_color: "#008844",
    account_email: "b@example.org",
    folder: "INBOX",
    from_addr: "sender@example.org",
    from_name: "Holz",
    subject: "Holzleiste",
    snippet: "Holz",
    to_addrs: ["b@example.org", "user@example.org"],
    cc_addrs: ["other@example.org", "a@example.org"],
    received_at: "2026-01-02T12:00:00Z",
    message_id_hdr: "ref@example.org",
    auth_results: { spf: "pass" },
    is_read: id === "two",
    labels: ["Work"],
    body_plain: "Holzleiste <unsafe>",
    body_html:
      id === "one"
        ? '<p>Hello</p><script>window.parent.postMessage("script","*")</script><img src="https://blocked.invalid/tracker" onerror="alert(1)">'
        : "",
    attachments: [{ id: "a", filename: "report.txt", size_bytes: 1024 }],
    enrichment: {
      category: "order",
      labels: ["Shipping"],
      summary: "Order",
      extracted: {
        tracking_number: "XYZ",
        carrier: "Post",
        invoice_amount: 0,
        appointment: {
          title: "Visit",
          start_iso: "2026-02-01T10:00:00Z",
          location: "Office",
        },
      },
    },
    possible_prompt_injection: true,
  }));
  messages.push(...extra.map((m) => ({ ...messages[1], ...m })));
  await page.route("**/*", (route) => {
    const req = route.request(),
      url = new URL(req.url()),
      pathname = url.pathname;
    if (url.origin !== "https://mail.example.org") {
      fail.push(req.url());
      return route.abort();
    }
    if (pathname.startsWith("/ui/")) {
      const file = pathname.slice(4) || "index.html";
      const dir = ["base.css", "skin.js"].includes(file)
        ? "../../../../sdk/go/moduleui"
        : ".";
      return route.fulfill({ path: path.join(__dirname, dir, file) });
    }
    const data = req.postDataJSON() || {};
    if (req.method() !== "GET") posts.push([req.method(), pathname, data]);
    if (pathname === "/accounts") return route.fulfill({ json: { accounts } });
    if (pathname === "/providers")
      return route.fulfill({ json: { providers } });
    if (pathname === "/messages")
      return route.fulfill({
        json: {
          messages: messages.filter(
            (m) =>
              !!m.is_deleted === (url.searchParams.get("view") === "trash"),
          ),
        },
      });
    if (pathname.startsWith("/messages/")) {
      const m = messages.find((m) => m.id === pathname.split("/")[2]);
      if (req.method() === "DELETE") messages.splice(messages.indexOf(m), 1);
      if (req.method() === "PATCH") Object.assign(m, data);
      return route.fulfill({ json: m });
    }
    if (pathname.startsWith("/rules")) {
      if (req.method() === "POST") rules.push({ ...data, id: "rule" });
      if (req.method() === "PUT") Object.assign(rules[0], data);
      if (req.method() === "DELETE") rules.pop();
      return route.fulfill({ json: { rules } });
    }
    return route.fulfill({ json: {} });
  });
  await page.goto("https://mail.example.org/ui/" + view);
  await page.waitForSelector(view ? "[data-edit-account]" : ".message");
  return { page, posts };
}

test("reader isolates HTML, highlights literal matches and updates flags, labels and Trash", async (t) => {
  const { page, posts } = await fixture(t);
  await page.keyboard.press("/");
  await page.keyboard.type("holz");
  await page.waitForSelector(".message mark");
  assert.equal(
    await page.locator(".message").first().locator("mark").count(),
    3,
  );
  await page.locator(".message").first().click();
  await page.frameLocator("#mailHTML").getByText("Hello").waitFor();
  assert.equal(
    await page.getAttribute("#mailHTML", "sandbox"),
    "allow-popups allow-popups-to-escape-sandbox",
  );
  await page.locator("#loadRemote").waitFor();
  assert.equal(
    await page.frameLocator("#mailHTML").locator("script").count(),
    0,
  );
  assert.equal(
    await page.locator('#filters [data-id="b"] small').textContent(),
    "0",
  );
  assert.deepEqual(posts[0], ["PATCH", "/messages/one", { is_read: true }]);
  assert.equal(
    await page.getAttribute("#reader a", "href"),
    "../messages/one/attachments/a",
  );
  assert.match(await page.textContent(".insight"), /Office/);
  await page.click("#plainButton");
  assert.equal(await page.textContent("#plain mark"), "Holz");
  await page.fill("#labels input", "Parcel");
  await page.press("#labels input", "Enter");
  await page.getByRole("button", { name: "Remove label Parcel" }).waitFor();
  await page.click("[data-label='0']");
  await page.waitForSelector("#labels button[data-label='1']", {
    state: "detached",
  });
  await page.keyboard.press("s");
  await page.waitForSelector(
    "#reader [data-flag=is_starred][aria-pressed=true]",
  );
  await page.waitForSelector(
    ".message[data-id=one] [data-star][aria-pressed=true]",
  );
  await page.keyboard.press("j");
  await page.waitForSelector(".message.current[data-id=two]");
  await page.keyboard.press("k");
  await page.waitForSelector(".message.current[data-id=one]");
  await page.click("[data-flag=is_deleted]");
  await page.waitForSelector(".message[data-id=one]", { state: "detached" });
  await page.click("#folders [data-view=trash]");
  await page.click(".message[data-id=one]");
  await page.getByRole("button", { name: "Restore from Trash" }).waitFor();
  page.once("dialog", (d) => d.accept());
  await page.click("#purge");
  await page.waitForSelector("#purge", { state: "detached" });
  assert.equal(posts.at(-1)[0], "DELETE");
});

test("markup in previews and plain bodies is shown as text", async (t) => {
  const { page } = await fixture(t, "", [
    {
      id: "three",
      from_name: "",
      from_addr: "",
      snippet:
        'Test --<br><strong>Acme Workshop</strong> - Support<br><small style="col…',
      body_plain:
        'Test --<br><strong>Acme Workshop</strong> - Support<br><small style="color:#888">Tom&#39;s desk &amp; <ada@example.org></small>',
    },
  ]);
  const row = page.locator(".message[data-id=three]");
  assert.equal(
    await row.locator(".snippet").textContent(),
    "Test -- Acme Workshop - Support",
  );
  assert.equal(await row.locator(".sender").textContent(), "(Unknown sender)");
  await row.click();
  assert.equal(
    await page.textContent("#plain"),
    "Test --\nAcme Workshop - Support\nTom's desk & <ada@example.org>",
  );
});

test("reply all, forward and file chips on a narrow screen", async (t) => {
  const { page, posts } = await fixture(t);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.keyboard.press("j");
  await page.waitForSelector("#reply");
  await page.keyboard.press("a");
  assert.equal(await page.inputValue("#send select"), "b");
  assert.equal(
    await page.inputValue("#send [name=cc]"),
    "user@example.org,other@example.org",
  );
  assert.match(await page.inputValue("#send [name=quote]"), /> Holzleiste/);
  await page.keyboard.press("Escape");
  await page.keyboard.press("f");
  assert.equal(
    await page.inputValue("#send [name=subject]"),
    "Fwd: Holzleiste",
  );
  assert.match(await page.inputValue("#send [name=quote]"), /From: Holz/);
  await page.fill("#send [name=to]", "to@example.org");
  const file = {
    name: "a.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("data"),
  };
  await page.setInputFiles("#files", [file, file]);
  await page.click("[data-remove='1']");
  await page.click("#send .primary");
  await page.waitForSelector("#composer", { state: "hidden" });
  const body = posts.at(-1)[2];
  assert.equal(body.in_reply_to, "");
  assert.deepEqual(body.attachments, [
    { filename: "a.txt", content_type: "text/plain", data_base64: "ZGF0YQ==" },
  ]);
});

test("settings preserve account credentials and support multi-condition rule editing", async (t) => {
  const { page, posts } = await fixture(t, "?view=settings");
  await page.click("[data-edit-account]");
  await page.fill("#accountForm [name=label]", "Inbox");
  await page.click("#accountForm .primary");
  await page.waitForSelector("#editAccount", { state: "hidden" });
  assert.equal(posts[0][2].password, "");
  assert.equal(posts[0][2].sync_mode, "pull_only");
  await page.click("#rulesTab");
  await page.click("#newRule");
  await page.fill("#ruleForm [name=name]", "Receipts");
  await page.fill("#conditions input", "Receipt");
  await page.click("#addCondition");
  await page
    .locator(".condition")
    .last()
    .locator("select")
    .first()
    .selectOption("has_attachment");
  await page.check("[name=star]");
  await page.click("#ruleForm .primary");
  await page.waitForSelector("[data-rule]");
  assert.deepEqual(posts.at(-1)[2].conditions[1], {
    field: "has_attachment",
    operator: "is_true",
    value: "true",
  });
  await page.click("[role=switch]");
  await page.getByText("Disabled").waitFor();
  await page.click("[data-rule] [data-edit]");
  await page.check("[name=archive]");
  await page.click("#ruleForm .primary");
  await page.waitForSelector("#ruleDialog", { state: "hidden" });
  assert.equal(posts.at(-1)[2].enabled, false);
  assert.equal(posts.at(-1)[2].actions.archive, true);
  page.once("dialog", (d) => d.accept());
  await page.click("[data-rule] [data-delete]");
  await page.waitForSelector("[data-rule]", { state: "detached" });
});
