/*
 * share.js — optional progressive enhancement. Pages work without it.
 *   - copy button on every <pre>
 *   - syntax highlighting (highlight.js from CDN, loaded only when a
 *     <code class="language-*"> exists; colors come from --syn-* in share.css)
 *   - dark / light theme toggle (persisted in localStorage)
 *   - wrap wide tables for horizontal scroll
 *   - client-side AES-256-GCM decryption for private shares (#gh-share-encrypted)
 * Include with: <script src="../../assets/share.js" defer></script>
 */
(() => {
  const HLJS = "https://cdn.jsdelivr.net/npm/@highlightjs/cdn-assets@11.11.1/highlight.min.js";
  const HLJS_SRI = "sha384-RH2xi4eIQ/gjtbs9fUXM68sLSi99C7ZWBRX1vDrVv6GQXRibxXLbwO2NGZB74MbU";
  const THEME_KEY = "share-color-scheme";
  const MASTER_SALT_PREFIX = "gh-share-master-v1:";
  const MASTER_ITERATIONS = 600000;

  function getCopyLiveRegion() {
    let region = document.querySelector(".copy-status.sr-only");
    if (!region) {
      region = document.createElement("span");
      region.className = "copy-status sr-only";
      region.setAttribute("role", "status");
      region.setAttribute("aria-live", "polite");
      region.setAttribute("aria-atomic", "true");
      document.body.appendChild(region);
    }
    return region;
  }

  function addCopyButtons() {
    const pres = document.querySelectorAll("pre");
    if (!pres.length) return;
    const liveRegion = getCopyLiveRegion();
    pres.forEach((pre) => {
      if (pre.querySelector(".copy-btn")) return;
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "copy-btn";
      btn.setAttribute("aria-label", "Copy code snippet");
      btn.textContent = "Copy";
      let resetTimer = null;
      btn.addEventListener("click", async () => {
        const target = pre.querySelector("code") || pre;
        const clone = target.cloneNode(true);
        clone.querySelectorAll(".copy-btn").forEach((el) => el.remove());
        let status = "Copied";
        try {
          await navigator.clipboard.writeText((clone.textContent || "").replace(/\n$/, ""));
        } catch {
          status = "Failed";
        }
        btn.textContent = status;
        liveRegion.textContent = "";
        liveRegion.textContent = status;
        clearTimeout(resetTimer);
        resetTimer = setTimeout(() => {
          btn.textContent = "Copy";
          if (liveRegion.textContent === status) liveRegion.textContent = "";
        }, 1500);
      });
      pre.appendChild(btn);
    });
  }

  function highlight() {
    const blocks = document.querySelectorAll('pre code[class*="language-"]');
    if (!blocks.length) return;
    if (window.hljs) {
      blocks.forEach((el) => {
        if (!el.classList.contains("hljs")) window.hljs.highlightElement(el);
      });
      return;
    }
    const s = document.createElement("script");
    s.src = HLJS;
    s.integrity = HLJS_SRI;
    s.crossOrigin = "anonymous";
    s.onload = () => blocks.forEach((el) => window.hljs.highlightElement(el));
    document.head.appendChild(s);
  }

  function wrapTables() {
    document.querySelectorAll(".page table").forEach((table) => {
      if (table.parentElement?.classList.contains("table-wrap")) return;
      const wrap = document.createElement("div");
      wrap.className = "table-wrap";
      table.parentNode.insertBefore(wrap, table);
      wrap.appendChild(table);
    });
  }

  function currentMode() {
    const theme = document.documentElement.getAttribute("data-theme");
    if (theme === "dark" || theme === "terminal") return "dark";
    if (theme === "paper") return "light";
    return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }

  function applyMode(mode, authoredTheme) {
    const root = document.documentElement;
    if (mode === "dark") {
      root.setAttribute("data-theme", authoredTheme === "terminal" ? "terminal" : "dark");
    } else {
      root.setAttribute("data-theme", "paper");
    }
  }

  function syncToggleLabel(btn) {
    const mode = currentMode();
    const next = mode === "dark" ? "light" : "dark";
    btn.setAttribute("aria-label", `Switch to ${next} theme`);
    btn.title = `Switch to ${next} theme`;
    btn.dataset.mode = mode;
    btn.textContent = mode === "dark" ? "☀" : "☾";
  }

  function initThemeToggle() {
    const root = document.documentElement;
    const authoredTheme = root.getAttribute("data-theme");
    const saved = localStorage.getItem(THEME_KEY);
    if (saved === "light" || saved === "dark") {
      applyMode(saved, authoredTheme);
    }

    if (document.querySelector(".theme-toggle")) return;

    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "theme-toggle";
    syncToggleLabel(btn);
    btn.addEventListener("click", () => {
      const next = currentMode() === "dark" ? "light" : "dark";
      applyMode(next, authoredTheme);
      localStorage.setItem(THEME_KEY, next);
      syncToggleLabel(btn);
    });
    document.body.appendChild(btn);
  }

  /* ------------------------------------------------ Private Share Decryption */

  function b64ToBytes(b64) {
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }

  function b64UrlToBytes(b64url) {
    let s = b64url.replace(/-/g, "+").replace(/_/g, "/");
    while (s.length % 4) s += "=";
    return b64ToBytes(s);
  }

  function bytesToB64(bytes) {
    let bin = "";
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    return btoa(bin);
  }

  async function importAesKey(rawBytes) {
    return crypto.subtle.importKey("raw", rawBytes, { name: "AES-GCM" }, false, ["decrypt"]);
  }

  async function aesGcmDecrypt(key, ivBytes, ctBytes) {
    return crypto.subtle.decrypt({ name: "AES-GCM", iv: ivBytes }, key, ctBytes);
  }

  async function derivePBKDF2(password, saltBytes, iterations) {
    const baseKey = await crypto.subtle.importKey(
      "raw",
      new TextEncoder().encode(password),
      "PBKDF2",
      false,
      ["deriveBits"]
    );
    const bits = await crypto.subtle.deriveBits(
      { name: "PBKDF2", salt: saltBytes, iterations, hash: "SHA-256" },
      baseKey,
      256
    );
    return new Uint8Array(bits);
  }

  function getFragmentKey() {
    const hash = (window.location.hash || "").replace(/^#/, "");
    if (!hash) return null;
    const params = new URLSearchParams(hash);
    if (params.has("k")) return params.get("k");
    if (hash.startsWith("k=")) return hash.slice(2);
    return null;
  }

  function sessionKeyName() {
    return "gh-share-dek:" + window.location.pathname;
  }

  function getSessionKey() {
    try {
      return sessionStorage.getItem(sessionKeyName());
    } catch {
      return null;
    }
  }

  function setSessionKey(b64url) {
    try {
      sessionStorage.setItem(sessionKeyName(), b64url);
    } catch {
      // Ignore storage quota or private browsing errors
    }
  }

  function clearSessionKey() {
    try {
      sessionStorage.removeItem(sessionKeyName());
    } catch {
      // Ignore storage errors
    }
  }

  async function hydrateEncryptedMedia(dekKey) {
    const nodes = document.querySelectorAll("[data-enc-src]");
    for (const el of nodes) {
      const src = el.getAttribute("data-enc-src");
      const mime = el.getAttribute("data-enc-mime") || "application/octet-stream";
      if (!src) continue;
      try {
        const resp = await fetch(src);
        if (!resp.ok) continue;
        const buf = new Uint8Array(await resp.arrayBuffer());
        if (buf.length < 13) continue;
        const iv = buf.slice(0, 12);
        const ct = buf.slice(12);
        const plain = await aesGcmDecrypt(dekKey, iv, ct);
        const blob = new Blob([plain], { type: mime });
        el.src = URL.createObjectURL(blob);
        el.removeAttribute("data-enc-src");
      } catch {
        // Leave element undecrypted on fetch/decrypt error
      }
    }
  }

  function bytesToB64Url(bytes) {
    return bytesToB64(bytes).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  }

  function parseDecryptedPayload(text) {
    const trimmed = text.trim();
    if (trimmed.startsWith("{")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && typeof parsed.body === "string") {
          return parsed;
        }
      } catch {
        // Legacy raw HTML payload
      }
    }
    return { body: text };
  }

  function applyDecryptedMetadata(payload) {
    if (typeof payload.title === "string" && payload.title) {
      document.title = payload.title;
      const h1 = document.querySelector("header.meta h1");
      if (h1) h1.textContent = payload.title;
    }

    const header = document.querySelector("header.meta");
    if (!header) return;

    if (Array.isArray(payload.tags) && payload.tags.length > 0) {
      const metaRow = header.querySelector("p:not(.lede)");
      if (metaRow) {
        for (const tag of payload.tags) {
          if (typeof tag !== "string" || !tag) continue;
          metaRow.appendChild(document.createTextNode(" "));
          const span = document.createElement("span");
          span.className = "tag";
          span.textContent = tag;
          metaRow.appendChild(span);
        }
      }
    }

    if (typeof payload.lede === "string" && payload.lede) {
      let lede = header.querySelector("p.lede");
      if (!lede) {
        lede = document.createElement("p");
        lede.className = "lede";
        header.appendChild(lede);
      }
      lede.textContent = payload.lede;
    }
  }

  async function renderDecryptedBody(container, env, dekBytes) {
    const dekKey = await importAesKey(dekBytes);
    const plainBuf = await aesGcmDecrypt(dekKey, b64ToBytes(env.iv), b64ToBytes(env.ct));
    const decoded = new TextDecoder().decode(plainBuf);
    const payload = parseDecryptedPayload(decoded);

    applyDecryptedMetadata(payload);

    const tpl = document.createElement("template");
    tpl.innerHTML = payload.body;
    // Scripts inserted via innerHTML are inert; re-create them so they run in order.
    tpl.content.querySelectorAll("script").forEach((old) => {
      const s = document.createElement("script");
      for (const { name, value } of old.attributes) s.setAttribute(name, value);
      s.textContent = old.textContent;
      s.async = false;
      old.replaceWith(s);
    });
    container.replaceWith(tpl.content);

    if (getFragmentKey() === null) {
      setSessionKey(bytesToB64Url(dekBytes));
    }

    await hydrateEncryptedMedia(dekKey);
    addCopyButtons();
    highlight();
    wrapTables();
  }

  async function unlockWithPassword(env, pwd) {
    if (env.password_slot) {
      try {
        const kek = await derivePBKDF2(
          pwd,
          b64ToBytes(env.password_slot.salt),
          env.password_slot.iterations || MASTER_ITERATIONS
        );
        const raw = await aesGcmDecrypt(
          await importAesKey(kek),
          b64ToBytes(env.password_slot.iv),
          b64ToBytes(env.password_slot.ct)
        );
        return new Uint8Array(raw);
      } catch {
        // Fall through to master_slot
      }
    }
    if (env.master_slot && env.owner) {
      try {
        const salt = new TextEncoder().encode(MASTER_SALT_PREFIX + env.owner.toLowerCase());
        const mk = await derivePBKDF2(pwd, salt, MASTER_ITERATIONS);
        const raw = await aesGcmDecrypt(
          await importAesKey(mk),
          b64ToBytes(env.master_slot.iv),
          b64ToBytes(env.master_slot.ct)
        );
        return new Uint8Array(raw);
      } catch {
        // Wrong password
      }
    }
    return null;
  }

  function renderUnlockForm(container, env, failed) {
    container.innerHTML = "";
    const form = document.createElement("form");
    form.className = "private-unlock";

    const field = document.createElement("div");
    field.className = "private-field";

    const input = document.createElement("input");
    input.type = "password";
    input.className = "private-input";
    input.placeholder = "Password";
    input.autocomplete = "current-password";
    input.enterKeyHint = "go";
    input.setAttribute("aria-label", "Password");
    input.autofocus = true;
    input.required = true;

    const submit = document.createElement("button");
    submit.type = "submit";
    submit.className = "private-submit";
    submit.setAttribute("aria-label", "Unlock");
    submit.textContent = "→";
    submit.disabled = true;

    field.append(input, submit);
    form.appendChild(field);

    const syncSubmit = () => {
      submit.disabled = input.disabled || !input.value;
    };

    const fail = () => {
      input.disabled = false;
      input.classList.remove("is-error");
      field.classList.remove("is-error");
      void field.offsetWidth; // restart the shake animation
      input.classList.add("is-error");
      field.classList.add("is-error");
      input.value = "";
      syncSubmit();
      input.focus();
    };
    const onInput = () => {
      input.classList.remove("is-error");
      field.classList.remove("is-error");
      syncSubmit();
    };
    input.addEventListener("input", onInput);
    input.addEventListener("change", onInput);

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const pwd = input.value;
      if (!pwd || input.disabled) return;
      input.disabled = true;
      input.classList.add("is-busy");
      submit.classList.add("is-busy");
      syncSubmit();
      try {
        const dekBytes = await unlockWithPassword(env, pwd);
        if (!dekBytes) throw new Error("wrong password");
        await renderDecryptedBody(container, env, dekBytes);
      } catch {
        input.classList.remove("is-busy");
        submit.classList.remove("is-busy");
        fail();
      }
    });

    container.appendChild(form);
    input.focus();
    if (failed) fail();
  }

  async function initPrivateShare() {
    const scriptEl = document.getElementById("gh-share-encrypted");
    const container = document.querySelector("[data-private-container]");
    if (!scriptEl || !container) return;

    if (!window.crypto?.subtle) {
      container.innerHTML =
        '<section class="private-lock"><p class="private-error">Web Crypto API requires HTTPS or localhost to decrypt this page.</p></section>';
      return;
    }

    let env;
    try {
      env = JSON.parse(scriptEl.textContent || "");
    } catch {
      container.innerHTML =
        '<section class="private-lock"><p class="private-error">Corrupted encrypted payload.</p></section>';
      return;
    }

    const fragKey = getFragmentKey();
    if (fragKey) {
      try {
        await renderDecryptedBody(container, env, b64UrlToBytes(fragKey));
        return;
      } catch {
        renderUnlockForm(container, env, true);
        return;
      }
    }

    const sessionKey = getSessionKey();
    if (sessionKey) {
      try {
        await renderDecryptedBody(container, env, b64UrlToBytes(sessionKey));
        return;
      } catch {
        clearSessionKey();
      }
    }
    renderUnlockForm(container, env, false);
  }

  function init() {
    addCopyButtons();
    highlight();
    wrapTables();
    initThemeToggle();
    initPrivateShare();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
