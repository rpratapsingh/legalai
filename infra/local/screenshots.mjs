// Takes a picture of every screen for docs/legalai-guide.html, from the demo matter.
// It drives a headless Chrome over its own protocol, so nothing has to be installed.
//   node screenshots.mjs demo.json ../../docs/screens [only,these]
// demo.json comes from demo.py. For the Word panel add "panel": {email, matter, review}. The two sign in as sample people on this computer.
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [demoFile, outDir, only] = process.argv.slice(2);
const d = JSON.parse(readFileSync(demoFile, "utf8"));
const BASE = process.env.LEGALAI_URL ?? "http://127.0.0.1:8080";
const CHROME = process.env.CHROME ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
mkdirSync(outDir, { recursive: true });

const m = `/matters/${d.matter}`;
// name, address, words that show the page is ready, then what to click (first match).
const shots = [
  ["home", "/", "Example Textiles"],
  ["client", `/clients/${d.client}`, "Loom supply dispute"],
  ["matter", m, "Loom supply dispute"],
  ["nothing", `${m}/threads/${d.threads.nothing ?? d.threads.files}`, null, []],
  ["law", `${m}/threads/${d.threads.law}`, null, ["source"]],
  ["answer", `${m}/threads/${d.threads.warning}`, null, ["source"]],
  ["file", `${m}/threads/${d.threads.warning}`, null, ["source", "text:Open the file"]],
  ["agent", `${m}/threads/${d.threads.agent}`, null, ["text:Worked through"]],
  ["part", `${m}/threads/${d.threads.agent}`, null, ["text:letter from the supplier.docx"]],
  ["plan", `${m}/threads/${d.threads.plan}`, "Approve and start"],
  // The second one sends the search, so the first works once for each demo matter.
  ["outside-plan", `${m}/threads/${d.threads.outside}`, "Tick the ones to send", ["tick"]],
  ["outside", `${m}/threads/${d.threads.outside}`, "Tick the ones to send", ["tick", "text:Approve and send"]],
  [
    "court-record",
    `/clients/${d.client}`,
    "Loom supply dispute",
    ["text:Create matter", "text:Start from a court record"],
  ],
  ["counterview", `${m}/threads/${d.threads.counterview}`, "What the other side could argue"],
  ["document", `${m}/threads/${d.threads.document}`, null, ["text:Open#last"]],
  ["work", `${m}/work`, "looms"],
  ["files", `${m}/files`, "notice scan.pdf"],
  ["related", `${m}/file?file=${d.files["supply agreement.docx"]}&related=true`, "Not related"],
  [
    "sharepoint",
    `${m}/files`,
    "notice scan.pdf",
    ["text:SharePoint link", "link:http://127.0.0.1:5559/sites/claims/claim", "text:Show files"],
  ],
  ["dates", `${m}/dates`, "2024"],
  ["findings", `${m}/findings`, null],
  ["table", `${m}/tables/${d.table}`, "amendment.docx", ["cell"]],
  ["draft", `/matters/${d.lease}/drafts/${d.draft}`, "Parties"],
  ["contract", `${m}/contract-reviews/${d.review}`, "Disputes"],
  ["facts", `${m}/facts`, "We act for the buyer"],
  ["search", "/", "Example Textiles", ["text:Search#last", "find:loom"]],
  ["bell", "/", "Example Textiles", ["bell"]],
  ["two-matters", `${m}/threads/${d.threads.both}`, "Lease of 21 River Street"],
  ["my-threads", "/threads", "No matter. Only you can see it."],
  ["law-thread", `/threads/${d.threads.own}`, "Nobody else can see this thread"],
  ["skills", "/skills", "Reply to a legal notice"],
  ["skill-menu", `${m}/threads/${d.threads.warning}`, null, ["type:/"]],
  ["people", `${m}/people`, "Arjun"],
  ["activity", `${m}/activity`, null],
  ["record", `${m}/record`, "Answers"],
  ["record-call", `${m}/record`, "Answers", ["answer-call"]],
  ["library", "/library", "sample"],
  ["playbook", `/library/${d.playbook}`, "Limit of liability"],
  ["admin-people", "/control", "Arjun", []],
  ["admin-groups", "/control", "Arjun", ["text:Groups"]],
  ["admin-walls", "/control", "Arjun", ["text:Ethical walls"]],
  ["admin-deletion", "/control", "Arjun", ["text:Deletion"]],
  ["admin-holds", "/control", "Arjun", ["text:Legal holds"]],
  ["admin-usage", "/control", "Arjun", ["text:Usage"]],
  ["admin-technical", "/control", "Arjun", ["text:Technical", "text:Longer tasks", "row"]],
  ["admin-rules", "/control", "Arjun", ["text:Review rules"]],
  ["admin-outside", "/control", "Arjun", ["text:Outside searches"]],
  ["admin-signin", "/control", "Arjun", ["text:Sign-in"]],
  ["admin-log", "/control", "Arjun", ["text:Activity#last"]],
];

// The same, on a screen as wide as a phone.
const phoneShots = [
  ["phone-thread", `${m}/threads/${d.threads.warning}`],
  ["phone-contract", `${m}/contract-reviews/${d.review}`, "Only what needs you"],
];

const profile = mkdtempSync(join(tmpdir(), "legalai-shots-"));
const chrome = spawn(
  CHROME,
  [
    "--headless=new",
    "--remote-debugging-port=0",
    `--user-data-dir=${profile}`,
    "--no-first-run",
    "--hide-scrollbars",
    "about:blank",
  ],
  { stdio: ["ignore", "ignore", "pipe"] },
);
const ws = await new Promise((ok, no) => {
  let seen = "";
  chrome.stderr.on("data", (b) => {
    seen += b;
    const at = seen.match(/ws:\/\/\S+/);
    if (at) ok(new WebSocket(at[0]));
  });
  chrome.on("exit", () => no(new Error("Chrome did not start")));
});
await new Promise((ok) => ws.addEventListener("open", ok, { once: true }));
let n = 0;
const waiting = new Map();
ws.addEventListener("message", (e) => {
  const r = JSON.parse(e.data);
  if (r.id) {
    waiting.get(r.id)?.(r);
    waiting.delete(r.id);
  }
});
const send = (method, params = {}, sessionId) =>
  new Promise((ok, no) => {
    waiting.set(++n, (r) => (r.error ? no(new Error(`${method}: ${r.error.message}`)) : ok(r.result)));
    ws.send(JSON.stringify({ id: n, method, params, sessionId }));
  });

/** A page in a room of its own, so two people can be signed in side by side. */
async function open(width = 1360, height = 850) {
  const { browserContextId } = await send("Target.createBrowserContext");
  const { targetId } = await send("Target.createTarget", { url: "about:blank", browserContextId });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const to = (method, params) => send(method, params, sessionId);
  await to("Page.enable");
  await to("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1.5, mobile: false });
  await to("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
  const js = async (expression) => {
    const r = await to("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(expression.slice(0, 80));
    return r.result.value;
  };
  const until = async (expression, what) => {
    for (let i = 0; i < 60; i++) {
      if (await js(expression).catch(() => false)) return;
      await sleep(250);
    }
    console.error(`  still waiting for ${what}`);
  };
  const go = async (path) => {
    await to("Page.navigate", { url: path.startsWith("http") ? path : BASE + path });
    await sleep(400);
    await until("document.readyState === 'complete' && document.body.innerText.trim().length > 40", path);
  };
  const picture = async (name) => {
    const { data } = await to("Page.captureScreenshot", { format: "webp", quality: 82 });
    writeFileSync(join(outDir, `${name}.webp`), Buffer.from(data, "base64"));
    console.log(name, Math.round((data.length * 0.75) / 1024), "KB");
  };
  return { js, until, go, picture };
}
const settled = "!/(Loading|Opening|Checking the next point)…?/.test(document.body.innerText)";
const finders = {
  bell: `[...document.querySelectorAll('button[aria-label^="Waiting for you"]')].find((b) => b.offsetParent)`,
  tick: `document.querySelector("fieldset input[type=checkbox]")`,
  row: `document.querySelector("table button[aria-expanded]")`,
  source: `[...document.querySelectorAll("article ul button")].at(0)`,
  cell: `[...document.querySelectorAll("table td button")].find((b) => /2024|Rs|INR/.test(b.innerText))`,
  "answer-call": `[...document.querySelectorAll("table tr")].find((r) => /Answers/.test(r.innerText))?.querySelector("button")`,
};
const finder = (what) => {
  if (!what.startsWith("text:")) return finders[what];
  const [words, last] = what.slice(5).split("#");
  return `[...document.querySelectorAll("button, summary, a")].filter((b) => b.innerText.trim().startsWith(${JSON.stringify(words)})).at(${last ? -1 : 0})`;
};

/** Signs in on the sample login of this computer, as anyone would. */
async function signIn(page, email, name) {
  await page.go("/");
  if (name) await page.picture(name);
  await page.js(
    `(() => { const f = document.createElement("form"); f.method = "post"; f.action = "/api/core/v1/auth/login"; const i = document.createElement("input"); i.name = "email"; i.value = ${JSON.stringify(email)}; f.append(i); document.body.append(f); f.submit(); })()`,
  );
  await page.until(`!!document.querySelector("input[type=password]")`, "the login page");
  await page.js(
    `(() => { document.querySelector("input[name=login]").value = ${JSON.stringify(email)}; document.querySelector("input[type=password]").value = "local-only"; document.querySelector("form").submit(); })()`,
  );
  await page.until(`location.origin === ${JSON.stringify(BASE)} && document.body.innerText.length > 60`, "the app");
}

/** The firm's switch, off by default. Off, such a thread can only be read. */
const firmSwitch = (page, path, body) =>
  page.js(
    `fetch("/api/core/v1/${path}", { method: "PUT", headers: { "Content-Type": "application/json" }, body: ${JSON.stringify(JSON.stringify(body))} }).then((r) => { if (!r.ok) throw new Error(r.status); })`,
  );
const twoMatters = (page, on) => firmSwitch(page, "two-matters", { on });
const outside = (page, on) =>
  firmSwitch(page, "outside-searches", {
    on,
    sources: on ? ["indian_kanoon", "example_board", "example_court"] : [],
  });
/** Nina connects the firm to the invented Microsoft, as an admin who also adds files. */
const connect = async (page) => {
  await disconnect(page);
  const { code, address } = await page.js(
    `fetch("/api/core/v1/microsoft/firm", { method: "POST" }).then((r) => r.json())`,
  );
  await fetch(address, { method: "POST", body: new URLSearchParams({ code, who: "nina@north.test" }) });
  await page.until(
    `fetch("/api/core/v1/microsoft/finish", { method: "POST" }).then((r) => r.json()).then((r) => r.state === "connected")`,
    "Microsoft",
  );
};
const disconnect = (page) =>
  page.js(`fetch("/api/core/v1/microsoft/firm", { method: "DELETE" }).then((r) => r.status)`);
const needsMicrosoft = ["sharepoint", "admin-signin"];
const needsOutside = ["outside-plan", "outside", "court-record", "admin-outside"];

try {
  const wanted = (name) => !only || only.split(",").includes(name);
  const page = await open();
  await signIn(page, "nina@north.test", wanted("sign-in") && "sign-in");
  for (const [name, path, words, clicks = []] of shots) {
    if (!wanted(name)) continue;
    if (name === "two-matters") await twoMatters(page, true);
    if (needsOutside.includes(name)) await outside(page, true);
    if (needsMicrosoft.includes(name)) await connect(page);
    await page.go(path);
    if (words) await page.until(`document.body.innerText.includes(${JSON.stringify(words)})`, `${name}: ${words}`);
    await page.until(settled, name);
    for (const c of clicks) {
      if (c.startsWith("link:")) {
        const box = `document.querySelector('section[aria-label="Add from a SharePoint link"] input')`;
        await page.until(`!!${box}`, `${name}: the box`);
        await page.js(
          `(() => { const t = ${box}; Object.getOwnPropertyDescriptor(Object.getPrototypeOf(t), "value").set.call(t, ${JSON.stringify(c.slice(5))}); t.dispatchEvent(new Event("input", { bubbles: true })); })()`,
        );
        await sleep(300);
        continue;
      }
      if (c.startsWith("type:") || c.startsWith("find:")) {
        const box = `document.querySelector(${JSON.stringify(c.startsWith("find:") ? "[role=dialog] input" : "form textarea")})`;
        await page.until(`!!${box}`, `${name}: the box`);
        await page.js(
          `(() => { const t = ${box}; t.focus(); Object.getOwnPropertyDescriptor(Object.getPrototypeOf(t), "value").set.call(t, ${JSON.stringify(c.slice(5))}); t.dispatchEvent(new Event("input", { bubbles: true })); })()`,
        );
        await sleep(1500);
        continue;
      }
      await page.until(`!!(${finder(c)})`, `${name}: ${c}`);
      await page.js(`(${finder(c)})?.click()`);
      if (c === "tick") await page.js(`(${finder(c)}).closest("fieldset").scrollIntoView({ block: "center" })`);
      await sleep(600);
    }
    await page.until(settled, name);
    await sleep(500);
    await page.picture(name);
    if (name === "two-matters") await twoMatters(page, false);
    if (needsOutside.includes(name)) await outside(page, false);
    if (needsMicrosoft.includes(name)) await disconnect(page);
  }
  if (wanted("settings")) {
    const other = await open();
    await signIn(other, "admin@example.test");
    await other.go("/settings");
    await other.until(`document.body.innerText.includes("Begin with the conclusion.")`, "settings");
    await other.picture("settings");
  }
  if (phoneShots.some(([name]) => wanted(name))) {
    const phone = await open(390, 640);
    await signIn(phone, "nina@north.test");
    for (const [name, path, words] of phoneShots) {
      if (!wanted(name)) continue;
      await phone.go(path);
      if (words) await phone.until(`document.body.innerText.includes(${JSON.stringify(words)})`, `${name}: ${words}`);
      await phone.until(settled, name);
      await sleep(800);
      await phone.picture(name);
    }
  }
  if (d.panel && wanted("word")) {
    // a review whose edits fit the text in our stand-in for Word
    const author = await open();
    await signIn(author, d.panel.email);
    await author.go("/word-addin/index.html");
    await author.until(`!!(${finder("text:Sign in")})`, "the panel");
    await author.js(`(${finder("text:Sign in")}).click()`);
    for (const [i, id] of [d.panel.matter, d.panel.review].entries()) {
      const box = `document.querySelectorAll("select")[${i}]`;
      await author.until(`!!${box}?.querySelector('option[value="${id}"]')`, "the panel's list");
      await author.js(
        `(() => { const s = ${box}; Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(s, "${id}"); s.dispatchEvent(new Event("change", { bubbles: true })); })()`,
      );
    }
    await sleep(2000);
    await author.picture("word");
  }
  if (wanted("review")) {
    const lawyer = await open();
    await signIn(lawyer, "reviewer@example.test");
    await lawyer.until(settled, "review");
    await sleep(1500);
    await lawyer.picture("review");
  }
} finally {
  ws.close();
  const over = new Promise((r) => chrome.once("exit", r));
  chrome.kill();
  await over;
  rmSync(profile, { recursive: true, force: true, maxRetries: 5 });
}
