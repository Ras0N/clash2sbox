(() => {
const $ = (sel) => document.querySelector(sel);

if (!window.ClashAuth) {
  const el = document.getElementById("status");
  if (el) el.textContent = "auth.js 未加载，请 Ctrl+F5 强制刷新";
  return;
}

// Avoid top-level const { api } — auth.js used to leak window.api and break app.js.
const auth = window.ClashAuth;
const api = auth.api.bind(auth);
const requireAdminOrRedirect = auth.requireAdminOrRedirect.bind(auth);

function subURL(uuid) {
  return `${location.origin}/sub/${uuid}`;
}

function fmtTime(v) {
  if (!v) return "-";
  try { return new Date(v).toLocaleString(); } catch { return v; }
}

function boolSelect(form, name, value) {
  const el = form && form.elements[name];
  if (el) el.value = value ? "true" : "false";
}

function readBool(form, name) {
  const el = form && form.elements[name];
  return el ? el.value === "true" : false;
}

function escapeHtml(s) {
  return String(s ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

function showMsg(el, text, ok) {
  if (!el) return;
  el.hidden = false;
  el.textContent = text;
  el.className = "msg " + (ok ? "ok" : "err");
}

function renderAuthBar(me) {
  const el = $("#auth-bar");
  if (!el) return;
  if (!me.auth_enabled) {
    el.innerHTML = `<span class="badge muted">鉴权关闭</span>
      <a class="ghost-link" href="/status.html">状态页</a>`;
    return;
  }
  el.innerHTML = `<span class="badge ok">admin</span>
    <a class="ghost-link" href="/status.html">状态页</a>
    <button type="button" class="ghost" id="logout-btn" style="padding:0.25rem 0.6rem">退出</button>`;
  $("#logout-btn")?.addEventListener("click", async () => {
    try { await api("/api/logout", { method: "POST", body: "{}" }); } catch {}
    location.replace("/login.html");
  });
}

async function loadStatus() {
  const st = await api("/api/status");
  const el = $("#status");
  if (!el) return;
  el.textContent =
    `v${st.version || "?"} · 监听${st.listen_ok === false ? "异常" : "成功"} · 订阅 ${st.subscription_count}/${st.enabled_count || 0} · 节点 ${st.node_total || 0} · UA ${st.default_ua || "-"} · TUN ${st.tun_enabled ? "on" : "off"} · mixed ${st.mixed_enabled ? "on" : "off"} · log ${st.log_level || "info"}`;
}

async function loadSettings() {
  const s = await api("/api/settings");
  const form = $("#settings-form");
  if (!form) return;
  form.elements.default_ua.value = s.default_ua || "";
  form.elements.log_level.value = s.log_level || "info";
  boolSelect(form, "mixed_enabled", !!s.mixed_enabled);
  form.elements.mixed_listen.value = s.mixed_listen || "127.0.0.1";
  form.elements.mixed_port.value = s.mixed_port || 2080;
  boolSelect(form, "tun_enabled", !!s.tun_enabled);
  form.elements.tun_stack.value = s.tun_stack || "mixed";
  boolSelect(form, "tun_auto_route", !!s.tun_auto_route);
  boolSelect(form, "tun_strict_route", !!s.tun_strict_route);
  form.elements.remote_dns.value = s.remote_dns || "";
  form.elements.local_dns.value = s.local_dns || "";
  boolSelect(form, "include_cn_direct", s.include_cn_direct !== false);
}

async function loadAuthSettings() {
  const a = await api("/api/auth/settings");
  const form = $("#auth-form");
  if (!form) return;
  boolSelect(form, "auth_enabled", !!a.auth_enabled);
  boolSelect(form, "guest_enabled", a.guest_enabled !== false);
  boolSelect(form, "protect_subscribe", !!a.protect_subscribe);
  form.elements.session_ttl_hours.value = a.session_ttl_hours || 168;
  form.elements.new_password.value = "";
  form.elements.current_password.value = "";
  const hint = $("#auth-hint");
  if (hint) {
    hint.textContent = a.password_set
      ? "用户名固定为 admin。已设置密码。忘记密码请用 --reset-auth --set-password。"
      : "用户名固定为 admin。尚未设置密码：在服务器执行 --set-password（Web 设密已关闭）。";
  }
}

async function loadList() {
  const list = await api("/api/subscriptions");
  const el = $("#list");
  if (!el) return;
  if (!list || list.length === 0) {
    el.textContent = "暂无订阅";
    return;
  }
  el.innerHTML = "";
  for (const s of list) {
    const item = document.createElement("div");
    item.className = "item";
    const badge = s.last_error
      ? `<span class="badge bad">失败</span>`
      : s.has_cache
        ? `<span class="badge ok">可用</span>`
        : `<span class="badge muted">未拉取</span>`;
    item.innerHTML = `
      <div class="item-top">
        <div class="item-title">${escapeHtml(s.name)} ${badge}</div>
        <div class="badge muted">节点 ${s.node_count || 0}</div>
      </div>
      <div class="meta">
        URL: ${escapeHtml(s.url)}<br/>
        UUID: <code>${escapeHtml(s.uuid)}</code><br/>
        UA: ${escapeHtml(s.user_agent || "(默认)")} · 刷新间隔: ${s.refresh_interval_sec || 0}s<br/>
        Sing-box: <code>${escapeHtml(subURL(s.uuid))}</code><br/>
        上次成功: ${fmtTime(s.last_success_at)} · 错误: ${escapeHtml(s.last_error || "-")}
      </div>
      <div class="actions">
        <button type="button" data-act="copy" data-id="${s.id}" data-uuid="${escapeHtml(s.uuid)}">复制订阅链接</button>
        <button type="button" class="ghost" data-act="refresh" data-id="${s.id}">重新拉取</button>
        <button type="button" class="ghost" data-act="nodes" data-id="${s.id}">节点列表</button>
        <button type="button" class="ghost" data-act="preview" data-id="${s.id}">预览 JSON</button>
        <button type="button" class="danger" data-act="delete" data-id="${s.id}">删除</button>
      </div>
    `;
    el.appendChild(item);
  }
}

async function refreshAll() {
  const results = await Promise.allSettled([
    loadStatus(),
    loadSettings(),
    loadAuthSettings(),
    loadList(),
  ]);
  const failed = results.find((r) => r.status === "rejected");
  if (failed) {
    const err = failed.reason;
    if (err && err.status === 401) {
      location.replace("/login.html");
      return;
    }
    const el = $("#status");
    if (el && el.textContent.includes("加载中")) {
      el.textContent = "部分加载失败: " + ((err && err.message) || "unknown");
    }
    throw err;
  }
}

$("#add-form")?.addEventListener("submit", async (e) => {
  e.preventDefault();
  const fd = new FormData(e.target);
  const body = {
    name: fd.get("name") || "",
    url: fd.get("url") || "",
    user_agent: fd.get("user_agent") || "",
    refresh_interval_sec: Number(fd.get("refresh_interval_sec") || 0),
  };
  try {
    showMsg($("#form-msg"), "正在添加并拉取…", true);
    await api("/api/subscriptions", { method: "POST", body: JSON.stringify(body) });
    e.target.reset();
    e.target.elements.refresh_interval_sec.value = "0";
    showMsg($("#form-msg"), "已添加", true);
    await Promise.all([loadStatus(), loadList()]);
  } catch (err) {
    showMsg($("#form-msg"), err.message, false);
    try { await loadList(); } catch {}
  }
});

$("#save-settings")?.addEventListener("click", async () => {
  const form = $("#settings-form");
  const body = {
    default_ua: form.elements.default_ua.value.trim(),
    log_level: form.elements.log_level.value.trim() || "info",
    mixed_enabled: readBool(form, "mixed_enabled"),
    mixed_listen: form.elements.mixed_listen.value.trim() || "127.0.0.1",
    mixed_port: Number(form.elements.mixed_port.value || 2080),
    tun_enabled: readBool(form, "tun_enabled"),
    tun_interface: "sb-tun",
    tun_stack: form.elements.tun_stack.value.trim() || "mixed",
    tun_auto_route: readBool(form, "tun_auto_route"),
    tun_strict_route: readBool(form, "tun_strict_route"),
    remote_dns: form.elements.remote_dns.value.trim() || "8.8.8.8",
    local_dns: form.elements.local_dns.value.trim() || "223.5.5.5",
    include_cn_direct: readBool(form, "include_cn_direct"),
  };
  try {
    await api("/api/settings", { method: "PUT", body: JSON.stringify(body) });
    showMsg($("#settings-msg"), "设置已保存，并已按新模板重建缓存配置", true);
    await Promise.all([loadStatus(), loadSettings(), loadList()]);
  } catch (err) {
    showMsg($("#settings-msg"), err.message, false);
  }
});

$("#save-auth")?.addEventListener("click", async () => {
  const form = $("#auth-form");
  const body = {
    auth_enabled: readBool(form, "auth_enabled"),
    guest_enabled: readBool(form, "guest_enabled"),
    protect_subscribe: readBool(form, "protect_subscribe"),
    session_ttl_hours: Number(form.elements.session_ttl_hours.value || 168),
  };
  const np = form.elements.new_password.value;
  const cp = form.elements.current_password.value;
  if (np) body.new_password = np;
  if (cp) body.current_password = cp;
  try {
    await api("/api/auth/settings", { method: "PUT", body: JSON.stringify(body) });
    if (body.auth_enabled) {
      const pwd = np || cp;
      if (pwd) {
        await api("/api/login", {
          method: "POST",
          body: JSON.stringify({ username: "admin", password: pwd }),
        });
      }
    }
    showMsg($("#auth-msg"), "安全设置已保存", true);
    const me = await api("/api/me");
    renderAuthBar(me);
    await loadAuthSettings();
  } catch (err) {
    if (err.status === 401) {
      showMsg($("#auth-msg"), "鉴权已开启，请重新登录", true);
      setTimeout(() => location.replace("/login.html"), 800);
      return;
    }
    showMsg($("#auth-msg"), err.message, false);
  }
});

$("#export-backup")?.addEventListener("click", async () => {
  try {
    const data = await api("/api/backup");
    const blob = new Blob([JSON.stringify(data, null, 2)], { type: "application/json" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `clash2sbox-backup-${new Date().toISOString().slice(0, 10)}.json`;
    a.click();
    URL.revokeObjectURL(a.href);
    showMsg($("#backup-msg"), "备份已导出", true);
  } catch (err) {
    showMsg($("#backup-msg"), err.message, false);
  }
});

$("#import-backup")?.addEventListener("change", async (e) => {
  const file = e.target.files && e.target.files[0];
  e.target.value = "";
  if (!file) return;
  try {
    const text = await file.text();
    const data = JSON.parse(text);
    data.replace = $("#import-replace").checked;
    const res = await api("/api/backup", { method: "POST", body: JSON.stringify(data) });
    showMsg($("#backup-msg"), `导入完成：${res.imported} 条订阅`, true);
    await Promise.all([loadStatus(), loadSettings(), loadList()]);
  } catch (err) {
    showMsg($("#backup-msg"), err.message, false);
  }
});

$("#reload")?.addEventListener("click", async () => {
  try {
    await refreshAll();
  } catch (err) {
    showMsg($("#form-msg"), err.message, false);
  }
});

$("#list")?.addEventListener("click", async (e) => {
  const btn = e.target.closest("button[data-act]");
  if (!btn) return;
  const id = btn.dataset.id;
  const uuid = btn.dataset.uuid;
  const act = btn.dataset.act;
  try {
    if (act === "copy") {
      await navigator.clipboard.writeText(subURL(uuid));
      showMsg($("#form-msg"), "已复制订阅链接", true);
    } else if (act === "refresh") {
      btn.disabled = true;
      const res = await api(`/api/subscriptions/${id}/refresh`, { method: "POST", body: "{}" });
      showMsg($("#form-msg"), `订阅 #${id} 已刷新，节点 ${res.node_count}`, true);
      await Promise.all([loadStatus(), loadList()]);
    } else if (act === "nodes") {
      const res = await api(`/api/subscriptions/${id}/nodes`);
      const rows = (res.nodes || []).map((n) =>
        `<tr><td>${escapeHtml(n.type)}</td><td>${escapeHtml(n.name)}</td><td>${escapeHtml(n.server)}</td><td>${n.port}</td></tr>`
      ).join("");
      $("#preview-title").textContent = `节点列表 (#${id}, ${res.count})`;
      $("#preview").innerHTML = `<table class="nodes-table"><thead><tr><th>类型</th><th>名称</th><th>服务器</th><th>端口</th></tr></thead><tbody>${rows}</tbody></table>`;
      $("#preview-box").hidden = false;
    } else if (act === "preview") {
      const text = await (async () => {
        const res = await fetch(`/api/subscriptions/${id}/preview`, {
          credentials: "include",
        });
        const body = await res.text();
        if (!res.ok) {
          let msg = body;
          try { msg = JSON.parse(body).error || body; } catch {}
          const err = new Error(msg);
          err.status = res.status;
          throw err;
        }
        return body;
      })();
      $("#preview-title").textContent = `配置预览 (#${id})`;
      $("#preview").textContent = text;
      $("#preview-box").hidden = false;
    } else if (act === "delete") {
      if (!confirm(`确认删除订阅 #${id}？`)) return;
      await api(`/api/subscriptions/${id}`, { method: "DELETE" });
      showMsg($("#form-msg"), `已删除 #${id}`, true);
      await Promise.all([loadStatus(), loadList()]);
    }
  } catch (err) {
    if (err.status === 401) {
      location.replace("/login.html");
      return;
    }
    showMsg($("#form-msg"), err.message, false);
    try { await loadList(); } catch {}
  } finally {
    btn.disabled = false;
  }
});

$("#close-preview")?.addEventListener("click", () => {
  $("#preview-box").hidden = true;
});

(async () => {
  try {
    const me = await requireAdminOrRedirect();
    if (!me) return;
    renderAuthBar(me);
    await refreshAll();
  } catch (err) {
    const el = $("#status");
    if (el) el.textContent = "服务不可用: " + ((err && err.message) || err);
  }
})();
})();
