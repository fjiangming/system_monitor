"use strict";

const $ = (selector) => document.querySelector(selector);
const $$ = (selector) => [...document.querySelectorAll(selector)];
const clamp = (value, min, max) => Math.min(max, Math.max(min, value));
const number = (value, fallback) => {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : fallback;
};
const formatGB = (value) => `${Math.max(0, value).toFixed(1)} GB`;

const demo = {
  view: "monitor",
  server: "server-1",
  period: "month",
  trafficScope: "total",
  alertScope: "total",
  alertEnabled: true,
  quota: 100,
  threshold: 80,
  theme: localStorage.getItem("monitor-theme") || "system",
};

const servers = {
  "server-1": {
    name: "服务器 1",
    interface: "eth0",
    rxRate: "0.48 Mbps",
    txRate: "1.22 Mbps",
    periods: {
      month: { label: "当月", note: "自然月累计，按服务时区计算", receive: 18.2, transmit: 63.2, rx: [0.7, 0.9, 1.1, 1.5, 1.2, 1.4, 1.8, 1.2, 1.0, 1.6, 1.7, 1.5, 1.8, 1.8], tx: [2.9, 3.4, 4.1, 4.8, 3.7, 4.6, 5.0, 3.8, 4.2, 4.8, 5.2, 4.6, 5.0, 5.1] },
      "7d": { label: "近 7 天", note: "最近 7 个自然日", receive: 4.5, transmit: 17.8, rx: [0.5, 0.8, 0.7, 0.6, 0.9, 0.4, 0.6], tx: [2.0, 2.4, 2.8, 2.1, 3.0, 2.5, 3.0] },
      prev: { label: "上月", note: "上一自然月", receive: 21.1, transmit: 74.7, rx: [1.2, 1.4, 1.1, 1.5, 1.6, 1.7, 1.3, 1.4, 1.6, 1.8, 1.4, 1.7, 1.5, 1.9], tx: [4.2, 4.8, 5.0, 4.5, 5.2, 5.4, 4.8, 5.1, 5.0, 5.6, 5.2, 5.5, 5.0, 5.4] },
    },
  },
  "server-2": {
    name: "服务器 2",
    interface: "ens3",
    rxRate: "0.19 Mbps",
    txRate: "0.61 Mbps",
    periods: {
      month: { label: "当月", note: "自然月累计，按服务时区计算", receive: 9.6, transmit: 28.7, rx: [0.4, 0.5, 0.6, 0.7, 0.5, 0.8, 0.6, 0.7, 0.5, 0.6, 0.8, 0.7, 0.6, 0.7], tx: [1.4, 1.9, 2.2, 2.0, 2.4, 2.1, 2.5, 1.8, 2.2, 2.4, 2.3, 2.1, 2.4, 2.3] },
      "7d": { label: "近 7 天", note: "最近 7 个自然日", receive: 2.2, transmit: 7.3, rx: [0.3, 0.2, 0.4, 0.3, 0.4, 0.3, 0.3], tx: [0.9, 1.0, 1.1, 0.8, 1.2, 1.1, 1.2] },
      prev: { label: "上月", note: "上一自然月", receive: 11.8, transmit: 32.4, rx: [0.7, 0.8, 0.9, 0.8, 0.7, 0.9, 0.8, 0.7, 0.9, 0.8, 0.8, 0.9, 0.8, 1.0], tx: [2.2, 2.4, 2.3, 2.5, 2.1, 2.4, 2.2, 2.3, 2.5, 2.4, 2.2, 2.6, 2.3, 2.5] },
    },
  },
};

const scopeLabel = (scope) => ({ receive: "入站", transmit: "出站", total: "出入站总流量" }[scope]);
const scopeValue = (data, scope) => scope === "receive" ? data.receive : scope === "transmit" ? data.transmit : data.receive + data.transmit;
const scopeHelp = (scope) => ({ receive: "仅入站累计超过阈值时提醒。", transmit: "仅出站累计超过阈值时提醒。", total: "出站 + 入站累计超过阈值时提醒。" }[scope]);
const currentServer = () => servers[demo.server];
const monthData = () => currentServer().periods.month;

function setText(selector, value) {
  const element = $(selector);
  if (element) element.textContent = value;
}

function toast(message) {
  const element = $("#demo-toast");
  element.textContent = message;
  element.classList.add("show");
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => element.classList.remove("show"), 2600);
}

function renderIcons() {
  window.lucide?.createIcons({ attrs: { "stroke-width": 1.7 } });
}

function setView(view) {
  demo.view = view;
  ["monitor", "events", "settings"].forEach((name) => {
    const element = $(`#${name}-view`);
    if (element) element.hidden = name !== view;
  });
  if (view === "monitor") {
    $("#server-list-view").hidden = false;
    $("#server-detail-view").hidden = true;
  }
  $$('[data-demo-view]').forEach((button) => button.classList.toggle("active", button.id === `nav-${view}`));
  if (view === "monitor") renderMonitor();
  renderIcons();
}

function setMonitorDetail(open) {
  $("#server-list-view").hidden = open;
  $("#server-detail-view").hidden = !open;
  renderDetail();
  renderIcons();
}

function renderChart(data) {
  const chart = $("#traffic-chart");
  const labels = $("#chart-labels");
  const combined = data.rx.map((value, index) => value + data.tx[index]);
  const selected = demo.trafficScope === "receive" ? data.rx : demo.trafficScope === "transmit" ? data.tx : combined;
  const maximum = Math.max(...combined, 1);
  chart.innerHTML = selected.map((value, index) => {
    if (demo.trafficScope === "total") {
      const receiveHeight = clamp(data.rx[index] / maximum * 100, 2, 100);
      const transmitHeight = clamp(data.tx[index] / maximum * 100, 2, 100);
      return `<div class="demo-chart-column"><div class="demo-chart-stack" title="${index + 1} 日 · 入站 ${formatGB(data.rx[index])} · 出站 ${formatGB(data.tx[index])}"><span class="demo-chart-bar receive" style="height:${receiveHeight}%"></span><span class="demo-chart-bar transmit" style="height:${transmitHeight}%"></span></div></div>`;
    }
    const height = clamp(value / maximum * 100, 4, 100);
    const kind = demo.trafficScope === "receive" ? " receive" : " transmit";
    return `<div class="demo-chart-column"><span class="demo-chart-bar${kind}" style="height:${height}%" title="${index + 1} 日 · ${scopeLabel(demo.trafficScope)} ${formatGB(value)}"></span></div>`;
  }).join("");
  labels.innerHTML = selected.map((_, index) => `<span>${index + 1}</span>`).join("");
  setText("#chart-scale", `单位：GB / 日 · ${scopeLabel(demo.trafficScope)}`);
}

function renderDetail() {
  const server = currentServer();
  const data = server.periods[demo.period];
  const month = server.periods.month;
  const selected = scopeValue(data, demo.trafficScope);
  const monthlyAlertUsed = scopeValue(month, demo.alertScope);
  const quota = Math.max(1, number(demo.quota, 100));
  const threshold = Math.max(1, number(demo.threshold, 80));
  const over = demo.alertEnabled && monthlyAlertUsed >= threshold;

  demo.quota = quota;
  demo.threshold = threshold;
  setText("#detail-crumb", server.name);
  setText("#detail-title", server.name);
  setText("#detail-sub", `最后采样 20 秒前 · Linux · ${server.interface}`);
  setText("#detail-interface", `网卡 ${server.interface}`);
  setText("#detail-period-scope", `${data.label} · ${scopeLabel(demo.trafficScope)}`);
  setText("#detail-period-note", data.note);
  setText("#detail-selected-total", formatGB(selected));
  setText("#detail-selected-label", scopeLabel(demo.trafficScope));
  setText("#detail-receive", formatGB(data.receive));
  setText("#detail-transmit", formatGB(data.transmit));
  setText("#detail-remaining", demo.period === "month" ? formatGB(quota - selected) : "—");
  setText("#detail-quota-label", formatGB(quota));
  setText("#detail-progress-label", demo.period === "month" ? `${scopeLabel(demo.trafficScope)}占套餐 ${(selected / quota * 100).toFixed(1)}%` : "历史范围不参与当前套餐余量计算");
  const progress = $("#detail-progress");
  progress.style.width = `${demo.period === "month" ? clamp(selected / quota * 100, 0, 100) : 0}%`;
  progress.classList.toggle("over", demo.period === "month" && selected >= quota);
  setText("#detail-rx-rate", server.rxRate);
  setText("#detail-tx-rate", server.txRate);
  setText("#interface-receive", formatGB(data.receive));
  setText("#interface-transmit", formatGB(data.transmit));
  setText("#breakdown-receive", formatGB(data.receive));
  setText("#breakdown-transmit", formatGB(data.transmit));
  setText("#breakdown-total", formatGB(data.receive + data.transmit));
  const total = data.receive + data.transmit;
  setText("#breakdown-receive-share", `${(data.receive / total * 100).toFixed(1)}% · ${(data.receive / data.rx.length).toFixed(1)} GB/日`);
  setText("#breakdown-transmit-share", `${(data.transmit / total * 100).toFixed(1)}% · ${(data.transmit / data.tx.length).toFixed(1)} GB/日`);
  setText("#breakdown-total-share", `100% · ${(total / data.rx.length).toFixed(1)} GB/日`);
  $$(".demo-breakdown-row").forEach((row) => row.classList.toggle("is-scope", row.dataset.breakdown === demo.trafficScope));
  renderChart(data);

  setText("#alert-scope-help", scopeHelp(demo.alertScope));
  setText("#detail-alert-title", !demo.alertEnabled ? "月流量提醒已关闭" : over ? "已达到提醒阈值" : "当前用量低于提醒阈值");
  setText("#detail-alert-text", !demo.alertEnabled ? "该服务器只保留统计，不会发送消息。" : over ? `${scopeLabel(demo.alertScope)} ${formatGB(monthlyAlertUsed)}，超过 ${formatGB(threshold)}；按当前勾选渠道发送提醒。` : `${scopeLabel(demo.alertScope)} ${formatGB(monthlyAlertUsed)}，距离提醒阈值还差 ${formatGB(threshold - monthlyAlertUsed)}。`);
  const alertPreview = $("#detail-alert-preview");
  alertPreview.classList.toggle("over", over);
  const alertIcon = alertPreview.querySelector("[data-lucide]");
  if (alertIcon) alertIcon.setAttribute("data-lucide", over ? "triangle-alert" : "circle-check");
  setText("#settings-dirty", "");
}

function renderMonitor() {
  const server = currentServer();
  setText("#detail-title", server.name);
  renderDetail();
}

function updateThemeIcon() {
  const button = $("#theme-toggle");
  if (!button) return;
  button.innerHTML = `<i data-lucide="${demo.theme === "dark" ? "sun" : "moon"}" aria-hidden="true"></i>`;
  renderIcons();
}

function markDirty() {
  setText("#settings-dirty", "有未保存修改");
}

function bind() {
  $$('[data-demo-view]').forEach((button) => button.addEventListener("click", (event) => {
    event.preventDefault();
    setView(button.dataset.demoView);
  }));
  $$('[data-open-server]').forEach((button) => button.addEventListener("click", () => {
    demo.server = button.dataset.openServer;
    setMonitorDetail(true);
  }));
  $("#detail-back").addEventListener("click", () => setMonitorDetail(false));
  $("#detail-refresh").addEventListener("click", () => toast("已刷新当前服务器的演示数据。"));
  $$('[data-period]').forEach((button) => button.addEventListener("click", () => {
    demo.period = button.dataset.period;
    $$('[data-period]').forEach((item) => item.classList.toggle("active", item === button));
    renderDetail();
    renderIcons();
  }));
  $$('[data-traffic-scope]').forEach((button) => button.addEventListener("click", () => {
    demo.trafficScope = button.dataset.trafficScope;
    $$('[data-traffic-scope]').forEach((item) => item.classList.toggle("active", item === button));
    renderDetail();
    renderIcons();
  }));
  $$('[data-alert-scope]').forEach((button) => button.addEventListener("click", () => {
    demo.alertScope = button.dataset.alertScope;
    $$('[data-alert-scope]').forEach((item) => item.classList.toggle("active", item === button));
    markDirty();
    renderDetail();
    renderIcons();
  }));
  $("#alert-enabled").addEventListener("change", (event) => { demo.alertEnabled = event.target.checked; markDirty(); renderDetail(); renderIcons(); });
  $("#quota-input").addEventListener("input", (event) => { demo.quota = number(event.target.value, 100); markDirty(); renderDetail(); });
  $("#threshold-input").addEventListener("input", (event) => { demo.threshold = number(event.target.value, 80); markDirty(); renderDetail(); });
  $$('[data-channel]').forEach((input) => input.addEventListener("change", markDirty));
  $("#save-alert").addEventListener("click", () => { setText("#settings-dirty", "已保存演示设置"); toast("已模拟保存当前服务器的月流量提醒。" ); });
  $("#send-test").addEventListener("click", () => toast("已模拟发送测试提醒到勾选渠道。"));
  $("#save-global").addEventListener("click", () => toast("已模拟保存全局通知渠道设置。"));
  $("#theme-toggle").addEventListener("click", () => { demo.theme = demo.theme === "dark" ? "light" : "dark"; document.documentElement.style.colorScheme = demo.theme; localStorage.setItem("monitor-theme", demo.theme); updateThemeIcon(); });
}

document.addEventListener("DOMContentLoaded", () => {
  document.documentElement.style.colorScheme = demo.theme === "system" ? "light dark" : demo.theme;
  bind();
  updateThemeIcon();
  renderMonitor();
  renderIcons();
});
