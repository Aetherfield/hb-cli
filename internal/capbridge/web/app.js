"use strict";

const start = document.getElementById("start");
const cancel = document.getElementById("cancel");
const status = document.getElementById("status");
const progress = document.getElementById("progress");
const page = document.querySelector("main");
const pct = document.getElementById("pct");
const steps = Object.fromEntries([...document.querySelectorAll(".steps li")].map((li) => [li.dataset.step, li]));
let current;
let cap;
let finished = false;
let delivering = false;
let loading;

window.CAP_CUSTOM_WASM_URL = new URL("vendor/cap.wasm", location.href).href;
window.CAP_PAKO_URL = new URL("vendor/pako.min.js", location.href).href;
window.CAP_SCRIPT_NONCE = document.querySelector('meta[name="cap-nonce"]').content;
window.CAP_SILENT = true;

function loadWidget() {
  if (window.Cap) return Promise.resolve();
  if (!loading) {
    loading = new Promise((resolve, reject) => {
      const script = document.createElement("script");
      script.src = "vendor/cap.min.js";
      script.nonce = window.CAP_SCRIPT_NONCE;
      script.onload = resolve;
      script.onerror = () => { script.remove(); reject(new Error("widget_load_failed")); };
      document.head.appendChild(script);
    }).catch((error) => { loading = undefined; throw error; });
  }
  return loading;
}

// step marks one line of the 进度 list: pending · active › done ✓ failed ✗.
function step(name, state) {
  if (state === "active") current = name;
  if (steps[name]) steps[name].dataset.state = state;
}

function failCurrent() {
  if (current && steps[current]?.dataset.state === "active") step(current, "failed");
}

function setProgress(value) {
  const v = Math.round(Math.max(0, Math.min(100, value)));
  progress.value = v;
  page.style.setProperty("--p", v);
  pct.textContent = v + "%";
}

function problem(code) {
  if (code === "instr_blocked" || code.startsWith("instr_automated")) return "Cap 没有接受当前浏览器，请用正常浏览器手动打开本机链接再试。";
  if (code === "wasm_load_failed" || code === "worker_spawn_failed") return "浏览器无法运行验证，请换一个支持 WebAssembly 和 Worker 的浏览器。";
  if (code === "rate_limited") return "Cap 请求太频繁，请稍后再手动重试。";
  return `验证未完成（${code}）。检查网络后可以手动重试；超时或关闭命令后，需要重新从终端发起。`;
}

start.addEventListener("click", async () => {
  page.dataset.capState = "working";
  delete page.dataset.capError;
  start.disabled = true;
  setProgress(0);
  for (const name of Object.keys(steps)) step(name, "pending");
  step("load", "active");
  status.textContent = "正在加载 Cap，请保持这个页面打开…";
  try {
    await loadWidget();
    if (finished) return;
    step("load", "done");
    step("solve", "active");
    cap = new window.Cap({ apiEndpoint: new URL("./", location.href).href });
    status.textContent = "浏览器正在计算和验证，请稍等…";
    await new Promise((resolve, reject) => {
      cap.addEventListener("progress", (event) => {
        const value = event.detail?.progress;
        if (Number.isFinite(value)) setProgress(value);
      });
      cap.addEventListener("error", (event) => reject(new Error(
        event.detail?.message === "rate_limited" ? "rate_limited" : event.detail?.code || "unknown"
      )));
      cap.solve().then((result) => {
        if (result?.success && result.token) resolve();
        else reject(new Error("no_token"));
      }, reject);
    });
    if (finished) return;
    step("solve", "done");
    step("deliver", "active");
    delivering = true;
    page.dataset.capState = "delivering";
    cancel.disabled = true;
    status.textContent = "验证已通过，正在交回结果…";
    const response = await fetch("complete", { method: "POST", credentials: "omit" });
    if (!response.ok) throw new Error(`delivery_${response.status}`);
    finished = true;
    page.dataset.capState = "complete";
    step("deliver", "done");
    setProgress(100);
    status.textContent = "验证结果已交回 hb。正在继续这一次操作，最终结果请看终端。现在可以关闭此页。";
    start.textContent = "验证已完成";
    cancel.hidden = true;
  } catch (error) {
    failCurrent();
    if (delivering) {
      finished = true;
      page.dataset.capState = "uncertain";
      cancel.hidden = true;
      status.textContent = "未能确认结果是否已交回，请回终端查看最终结果，不要重复提交。";
    } else if (!finished) {
      page.dataset.capState = "failed";
      page.dataset.capError = error?.message || "unknown";
      status.textContent = problem(error?.message || "unknown");
      start.textContent = "再试一次";
      start.disabled = false;
    }
  } finally {
    cap?.widget.remove();
    cap = undefined;
  }
});

cancel.addEventListener("click", async () => {
  finished = true;
  page.dataset.capState = "canceled";
  failCurrent();
  start.disabled = true;
  cancel.disabled = true;
  cap?.widget.remove();
  try {
    const response = await fetch("cancel", { method: "POST", credentials: "omit" });
    if (!response.ok) throw new Error("cancel_failed");
    status.textContent = "已取消本次验证，可以关闭此页。";
  } catch {
    status.textContent = "本机服务未响应，请回终端按 Ctrl+C 结束等待。";
  }
});

window.addEventListener("pagehide", () => {
  if (!finished && !delivering) navigator.sendBeacon("cancel");
});
