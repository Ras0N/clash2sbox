(() => {
  async function api(path, options = {}) {
    const { headers: optHeaders, ...rest } = options;
    const headers = {
      "Content-Type": "application/json",
      ...(optHeaders || {}),
    };
    const res = await fetch(path, {
      credentials: "include",
      ...rest,
      headers,
    });
    if (res.status === 204) return null;
    const text = await res.text();
    let data = null;
    try { data = text ? JSON.parse(text) : null; } catch { data = { raw: text }; }
    if (!res.ok) {
      const err = new Error((data && data.error) || res.statusText || "request failed");
      err.status = res.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  function formatUptime(totalSec) {
    totalSec = Math.max(0, Math.floor(totalSec));
    const d = Math.floor(totalSec / 86400);
    const h = Math.floor((totalSec % 86400) / 3600);
    const m = Math.floor((totalSec % 3600) / 60);
    const s = totalSec % 60;
    const parts = [];
    if (d > 0) parts.push(`${d}d`);
    if (h > 0 || d > 0) parts.push(`${h}h`);
    parts.push(`${m}m`);
    parts.push(`${String(s).padStart(2, "0")}s`);
    return parts.join(" ");
  }

  function startUptimeClock(startedAtISO, el) {
    const started = new Date(startedAtISO).getTime();
    const tick = () => {
      if (!el) return;
      const sec = (Date.now() - started) / 1000;
      el.textContent = formatUptime(sec);
    };
    tick();
    return setInterval(tick, 1000);
  }

  async function fetchMe() {
    return api("/api/me");
  }

  /** Gate admin page: unauthenticated users always go to status.html. */
  async function requireAdminOrRedirect() {
    const me = await fetchMe();
    if (!me.auth_enabled) return me;
    if (me.authenticated && me.role === "admin") return me;
    location.replace("/status.html");
    return null;
  }

  window.ClashAuth = {
    api,
    formatUptime,
    startUptimeClock,
    fetchMe,
    requireAdminOrRedirect,
  };
})();
