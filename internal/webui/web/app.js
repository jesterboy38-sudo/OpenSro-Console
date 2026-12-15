// OpenSRO Console - frontend. Talks only to this same agent's own /api/
// routes (session cookie auth); never calls OpenSRO's own admin ports
// directly from the browser - the control-agent is the only thing that
// does that, loopback-to-loopback, as its own code (internal/opensroapi)
// shows.

async function api(path, options = {}) {
  const response = await fetch("/api" + path, {
    method: options.method || "GET",
    headers: options.body ? { "Content-Type": "application/json" } : {},
    body: options.body ? JSON.stringify(options.body) : undefined,
    credentials: "same-origin",
  });
  const text = await response.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch (_) { data = text; }
  if (!response.ok) {
    const message = (data && data.error) ? data.error : `request failed (${response.status})`;
    throw new Error(message);
  }
  return data;
}

function show(id) {
  document.querySelectorAll(".screen").forEach((el) => el.classList.add("hidden"));
  document.getElementById(id).classList.remove("hidden");
}

function switchTab(name) {
  document.querySelectorAll(".tab").forEach((btn) => btn.classList.toggle("active", btn.dataset.tab === name));
  document.querySelectorAll(".tab-panel").forEach((panel) => panel.classList.toggle("hidden", panel.id !== "tab-" + name));
}

// --- boot ------------------------------------------------------------------

async function boot() {
  try {
    const me = await api("/whoami");
    document.getElementById("whoami").textContent = me.username;
    show("app-screen");
    refreshServerStatus();
  } catch (_) {
    show("login-screen");
  }
}

document.getElementById("login-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const errorBox = document.getElementById("login-error");
  errorBox.textContent = "";
  try {
    await api("/login", {
      method: "POST",
      body: {
        Username: document.getElementById("login-username").value,
        Password: document.getElementById("login-password").value,
      },
    });
    boot();
  } catch (err) {
    errorBox.textContent = err.message;
  }
});

document.getElementById("logout-button").addEventListener("click", async () => {
  await api("/logout", { method: "POST" });
  show("login-screen");
});

document.querySelectorAll(".tab").forEach((btn) => {
  btn.addEventListener("click", () => switchTab(btn.dataset.tab));
});

// --- server tab --------------------------------------------------------

async function refreshServerStatus() {
  const components = await api("/server/status");
  const body = document.querySelector("#server-status-table tbody");
  body.innerHTML = "";
  for (const component of components) {
    const row = document.createElement("tr");
    row.innerHTML = `<td>${component.name}</td><td>${component.addr}</td>` +
      `<td class="${component.up ? "status-up" : "status-down"}">${component.up ? "Up" : "Down"}</td>`;
    body.appendChild(row);
  }
}

document.getElementById("server-refresh").addEventListener("click", refreshServerStatus);
document.getElementById("server-start").addEventListener("click", async () => {
  await api("/server/start", { method: "POST" }).catch((err) => alert(err.message));
  refreshServerStatus();
});
document.getElementById("server-stop").addEventListener("click", async () => {
  if (!confirm("Stop the server? Players currently online will be disconnected.")) return;
  await api("/server/stop", { method: "POST" }).catch((err) => alert(err.message));
  refreshServerStatus();
});

// --- accounts tab --------------------------------------------------------

document.getElementById("create-account-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const result = document.getElementById("account-result");
  try {
    const account = await api("/accounts", {
      method: "POST",
      body: {
        ID: document.getElementById("account-id").value,
        Password: document.getElementById("account-password").value,
      },
    });
    result.textContent = "Created: " + JSON.stringify(account, null, 2);
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
});

document.getElementById("lookup-account-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  await lookupAccount();
});

async function lookupAccount() {
  const result = document.getElementById("account-result");
  const id = document.getElementById("lookup-account-id").value;
  try {
    const account = await api("/accounts/" + encodeURIComponent(id));
    result.textContent = JSON.stringify(account, null, 2);
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
}

async function setAccountDisabled(disabled) {
  const result = document.getElementById("account-result");
  const id = document.getElementById("lookup-account-id").value;
  try {
    await api("/accounts/" + encodeURIComponent(id) + "/disabled", { method: "PUT", body: { Disabled: disabled } });
    result.textContent = (disabled ? "Disabled " : "Re-enabled ") + id;
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
}
document.getElementById("disable-account-button").addEventListener("click", () => setAccountDisabled(true));
document.getElementById("enable-account-button").addEventListener("click", () => setAccountDisabled(false));

// --- grants tab --------------------------------------------------------

document.getElementById("lookup-character-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const result = document.getElementById("grants-result");
  try {
    const data = await api("/characters/" + encodeURIComponent(document.getElementById("character-name").value));
    result.textContent = JSON.stringify(data, null, 2);
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
});

document.getElementById("grant-silk-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const result = document.getElementById("grants-result");
  try {
    const data = await api("/grants/silk", {
      method: "POST",
      body: {
        Character: document.getElementById("silk-character").value,
        Amount: Number(document.getElementById("silk-amount").value),
        Reason: document.getElementById("silk-reason").value,
      },
    });
    result.textContent = JSON.stringify(data, null, 2);
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
});

// --- item picker (Grant item) ----------------------------------------------
// Replaces a bare "type the exact codename" box: search OpenSRO's own item
// catalog by name or codename (served by the control-agent from
// internal/itemcatalog, which runs OpenSRO's own sro-item-catalog tool -
// not a re-parse of its textdata), click a result to select it.

function escapeHtml(value) {
  return String(value).replace(/[&<>"']/g, (ch) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  })[ch]);
}

function iconUrl(iconValue) {
  return "/api/items/icon?icon=" + encodeURIComponent(iconValue || "");
}

// Icons that fail to decode/fetch (a handful of items use placeholder or
// unusual values) fall back to this blank tile instead of a broken-image
// glyph - set once on error, not retried.
function onIconError(img) {
  img.onerror = null;
  img.classList.add("icon-missing");
  img.removeAttribute("src");
}

function clearItemSelection() {
  document.getElementById("item-codename").value = "";
  const selected = document.getElementById("item-selected");
  selected.classList.remove("has-selection");
  selected.innerHTML = "No item selected yet - search above and click one.";
}

function renderItemResults(items, total) {
  const box = document.getElementById("item-search-results");
  if (!items.length) {
    box.classList.add("hidden");
    box.innerHTML = "";
    return;
  }
  box.classList.remove("hidden");
  box.innerHTML =
    items
      .map(
        (item) => `
      <div class="item-row" data-codename="${escapeHtml(item.codename)}" data-name="${escapeHtml(item.name)}" data-icon="${escapeHtml(item.icon || "")}">
        <img class="item-icon" src="${iconUrl(item.icon)}" loading="lazy" onerror="onIconError(this)" alt="" />
        <span class="item-name">${escapeHtml(item.name)}</span>
        <span class="item-codename">${escapeHtml(item.codename)}</span>
      </div>`
      )
      .join("") +
    (total > items.length
      ? `<div class="item-row more-note">${total - items.length} more match${total - items.length === 1 ? "" : "es"} not shown - try a more specific search</div>`
      : "");

  box.querySelectorAll(".item-row[data-codename]").forEach((row) => {
    row.addEventListener("click", () => {
      document.getElementById("item-codename").value = row.dataset.codename;
      const selected = document.getElementById("item-selected");
      selected.classList.add("has-selection");
      selected.innerHTML = `
        <img class="item-icon item-icon-large" src="${iconUrl(row.dataset.icon)}" onerror="onIconError(this)" alt="" />
        <span>${escapeHtml(row.dataset.name)} <span class="item-codename">(${escapeHtml(row.dataset.codename)})</span></span>`;
      box.classList.add("hidden");
      document.getElementById("item-search").value = row.dataset.name;
    });
  });
}

// Populated once at load; "All items" is already in the markup as the
// empty-value default option, so this only adds the real categories.
api("/items/categories")
  .then((data) => {
    const select = document.getElementById("item-category");
    (data.categories || []).forEach((name) => {
      if (name === "All items") return;
      const option = document.createElement("option");
      option.value = name;
      option.textContent = name;
      select.appendChild(option);
    });
  })
  .catch(() => {
    // Non-fatal: the picker still works with "All items" only.
  });

function runItemSearch() {
  const query = document.getElementById("item-search").value.trim();
  clearItemSelection();
  const status = document.getElementById("item-search-status");
  const category = document.getElementById("item-category").value;
  const minLevel = document.getElementById("item-min-level").value;
  const maxLevel = document.getElementById("item-max-level").value;
  let url = "/items?q=" + encodeURIComponent(query) + "&limit=300";
  if (category) url += "&category=" + encodeURIComponent(category);
  if (minLevel) url += "&minLevel=" + encodeURIComponent(minLevel);
  if (maxLevel) url += "&maxLevel=" + encodeURIComponent(maxLevel);
  return (async () => {
    try {
      status.textContent = "Searching...";
      const data = await api(url);
      const total = data.total || 0;
      status.textContent = total ? `${total} match${total === 1 ? "" : "es"}` : "No matches";
      renderItemResults(data.items || [], total);
    } catch (err) {
      status.textContent = "Error: " + err.message;
      renderItemResults([], 0);
    }
  })();
}

let itemSearchTimer = null;
document.getElementById("item-search").addEventListener("input", () => {
  clearTimeout(itemSearchTimer);
  itemSearchTimer = setTimeout(runItemSearch, 250);
});
document.getElementById("item-category").addEventListener("change", runItemSearch);
document.getElementById("item-min-level").addEventListener("change", runItemSearch);
document.getElementById("item-max-level").addEventListener("change", runItemSearch);

document.getElementById("grant-item-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const result = document.getElementById("grants-result");
  const codename = document.getElementById("item-codename").value;
  if (!codename) {
    result.textContent = "Error: search for an item above and click it first.";
    return;
  }
  try {
    const data = await api("/grants/items", {
      method: "POST",
      body: {
        Character: document.getElementById("item-character").value,
        Reason: document.getElementById("item-reason").value,
        Items: [{ Codename: codename, Count: Number(document.getElementById("item-count").value) }],
      },
    });
    result.textContent = JSON.stringify(data, null, 2);
    document.getElementById("item-search").value = "";
    clearItemSelection();
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
});

document.getElementById("kick-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const result = document.getElementById("grants-result");
  const name = document.getElementById("kick-character").value;
  try {
    const data = await api("/characters/" + encodeURIComponent(name) + "/kick", {
      method: "POST",
      body: { Reason: document.getElementById("kick-reason").value, Clause: "console" },
    });
    result.textContent = JSON.stringify(data, null, 2);
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
});

// --- settings tab --------------------------------------------------------

async function refreshSettings() {
  const settings = await api("/settings");
  const body = document.querySelector("#settings-table tbody");
  body.innerHTML = "";
  for (const setting of settings) {
    const row = document.createElement("tr");
    const inputId = "setting-input-" + setting.key;
    row.innerHTML =
      `<td title="${setting.help || ""}">${setting.label || setting.key}</td>` +
      `<td>${setting.group || ""}</td>` +
      `<td>${setting.value}${setting.unit ? " " + setting.unit : ""}</td>` +
      `<td>${setting.default}</td>` +
      `<td><input id="${inputId}" value="${setting.value}" /></td>` +
      `<td><button data-key="${setting.key}" class="apply-setting">Apply</button></td>`;
    body.appendChild(row);
  }
  body.querySelectorAll(".apply-setting").forEach((button) => {
    button.addEventListener("click", async () => {
      const key = button.dataset.key;
      const value = document.getElementById("setting-input-" + key).value;
      try {
        const result = await api("/settings/" + encodeURIComponent(key), {
          method: "POST",
          body: { To: value, Reason: "changed from OpenSRO Console" },
        });
        alert(key + ": " + result.result);
        refreshSettings();
      } catch (err) {
        alert(err.message);
      }
    });
  });
}
async function refreshBootSettings() {
  const settings = await api("/settings/boot");
  const body = document.querySelector("#boot-settings-table tbody");
  body.innerHTML = "";
  for (const setting of settings) {
    const row = document.createElement("tr");
    const inputId = "boot-setting-input-" + setting.env;
    row.innerHTML =
      `<td title="${setting.help || ""}">${setting.label || setting.env}</td>` +
      `<td>${setting.value || "(unset - default " + (setting.default || "none") + ")"}</td>` +
      `<td><input id="${inputId}" value="${setting.value || ""}" /></td>` +
      `<td><button data-env="${setting.env}" class="apply-boot-setting">Save</button></td>`;
    body.appendChild(row);
  }
  body.querySelectorAll(".apply-boot-setting").forEach((button) => {
    button.addEventListener("click", async () => {
      const env = button.dataset.env;
      const value = document.getElementById("boot-setting-input-" + env).value;
      try {
        await api("/settings/boot/" + encodeURIComponent(env), { method: "POST", body: { To: value } });
        alert(env + ": saved. This will not take effect until the server stack is restarted (Servers tab).");
        refreshBootSettings();
      } catch (err) {
        alert(err.message);
      }
    });
  });
}
document.getElementById("settings-refresh").addEventListener("click", () => {
  refreshSettings();
  refreshBootSettings();
});

// --- update tab --------------------------------------------------------

document.getElementById("update-check").addEventListener("click", async () => {
  const result = document.getElementById("update-result");
  try {
    const status = await api("/update/check");
    result.textContent = status.upToDate
      ? `Up to date (${status.currentCommit.slice(0, 8)}).`
      : `Update available: ${status.currentCommit.slice(0, 8)} -> ${status.remoteCommit.slice(0, 8)}`;
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
});

document.getElementById("update-apply").addEventListener("click", async () => {
  if (!confirm("Pull the latest OpenSRO code and rebuild? The server should be stopped first.")) return;
  const result = document.getElementById("update-result");
  result.textContent = "Updating...";
  try {
    const outcome = await api("/update/apply", { method: "POST" });
    result.textContent = (outcome.log || []).join("\n") + `\n\nElapsed: ${outcome.elapsed}`;
  } catch (err) {
    result.textContent = "Error: " + err.message;
  }
});

boot();
