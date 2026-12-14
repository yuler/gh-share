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
  const THEME_KEY = "share-color-scheme";
  const MASTER_SALT_PREFIX = "gh-share-master-v1:";
  const MASTER_ITERATIONS = 600000;
  const MASTER_STORAGE_PREFIX = "gh-share-master-key:";

  function addCopyButtons() {
    document.querySelectorAll("pre").forEach((pre) => {
      if (pre.querySelector(".copy-btn")) return;
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "copy-btn";
      btn.textContent = "Copy";
      btn.addEventListener("click", async () => {
        const code = pre.querySelector("code") || pre;
        try {
          await navigator.clipboard.writeText(code.innerText.replace(/\n$/, ""));
          btn.textContent = "Copied";
        } catch {
          btn.textContent = "Failed";
        }
        setTimeout(() => (btn.textContent = "Copy"), 1500);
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

  function addForgetMasterLink(owner) {
    const footer = document.querySelector(".page > footer");
    if (!footer || footer.querySelector(".private-forget")) return;
    const sep = document.createTextNode(" · ");
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "private-forget";
    btn.textContent = "Forget saved key";
    btn.addEventListener("click", () => {
      localStorage.removeItem(MASTER_STORAGE_PREFIX + owner);
      window.location.reload();
    });
    footer.appendChild(sep);
    footer.appendChild(btn);
  }

  async function renderDecryptedBody(container, env, dekBytes, usedSavedMaster) {
    const dekKey = await importAesKey(dekBytes);
    const plainBuf = await aesGcmDecrypt(dekKey, b64ToBytes(env.iv), b64ToBytes(env.ct));
    const html = new TextDecoder().decode(plainBuf);

    const tpl = document.createElement("template");
    tpl.innerHTML = html;
    container.replaceWith(tpl.content);

    await hydrateEncryptedMedia(dekKey);
    addCopyButtons();
    highlight();
    wrapTables();

    if (usedSavedMaster && env.owner) {
      addForgetMasterLink(env.owner);
    }
  }

  function renderUnlockForm(container, env, initialError) {
    const hasPwdSlot = Boolean(env.password_slot);
    const hasMasterSlot = Boolean(env.master_slot);
    const hint = hasPwdSlot
      ? "Enter the share password (or owner master password) to unlock."
      : "This private share requires a key link (#k=...) or the owner's master password.";

    container.innerHTML = "";
    const box = document.createElement("section");
    box.className = "private-lock";

    const heading = document.createElement("h2");
    heading.textContent = "🔒 Locked Content";
    box.appendChild(heading);

    const desc = document.createElement("p");
    desc.className = "private-hint";
    desc.textContent = hint;
    box.appendChild(desc);

    const form = document.createElement("form");
    form.className = "private-form";

    const row = document.createElement("div");
    row.className = "private-input-row";

    const input = document.createElement("input");
    input.type = "password";
    input.className = "private-input";
    input.placeholder = hasPwdSlot ? "Password" : "Master password";
    input.autocomplete = "current-password";
    input.required = true;

    const submit = document.createElement("button");
    submit.type = "submit";
    submit.className = "private-btn";
    submit.textContent = "Unlock";

    row.appendChild(input);
    row.appendChild(submit);
    form.appendChild(row);

    let rememberCheckbox = null;
    if (hasMasterSlot) {
      const label = document.createElement("label");
      label.className = "private-remember";
      rememberCheckbox = document.createElement("input");
      rememberCheckbox.type = "checkbox";
      label.appendChild(rememberCheckbox);
      label.appendChild(document.createTextNode(" Remember master key on this device"));
      form.appendChild(label);
    }

    const errEl = document.createElement("p");
    errEl.className = "private-error";
    errEl.setAttribute("role", "alert");
    if (initialError) errEl.textContent = initialError;
    form.appendChild(errEl);

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const pwd = input.value;
      if (!pwd) return;

      submit.disabled = true;
      submit.textContent = "Unlocking…";
      errEl.textContent = "";

      try {
        let dekBytes = null;
        let unlockedByMaster = false;
        let derivedMaster = null;

        if (env.password_slot) {
          try {
            const kek = await derivePBKDF2(
              pwd,
              b64ToBytes(env.password_slot.salt),
              env.password_slot.iterations || MASTER_ITERATIONS
            );
            const kekKey = await importAesKey(kek);
            const raw = await aesGcmDecrypt(
              kekKey,
              b64ToBytes(env.password_slot.iv),
              b64ToBytes(env.password_slot.ct)
            );
            dekBytes = new Uint8Array(raw);
          } catch {
            // Fall through to master_slot
          }
        }

        if (!dekBytes && env.master_slot && env.owner) {
          try {
            const salt = new TextEncoder().encode(MASTER_SALT_PREFIX + env.owner.toLowerCase());
            derivedMaster = await derivePBKDF2(pwd, salt, MASTER_ITERATIONS);
            const mkKey = await importAesKey(derivedMaster);
            const raw = await aesGcmDecrypt(
              mkKey,
              b64ToBytes(env.master_slot.iv),
              b64ToBytes(env.master_slot.ct)
            );
            dekBytes = new Uint8Array(raw);
            unlockedByMaster = true;
          } catch {
            // Wrong password
          }
        }

        if (!dekBytes) {
          errEl.textContent = "Incorrect password. Please try again.";
          submit.disabled = false;
          submit.textContent = "Unlock";
          input.focus();
          input.select();
          return;
        }

        if (unlockedByMaster && derivedMaster && rememberCheckbox?.checked && env.owner) {
          localStorage.setItem(MASTER_STORAGE_PREFIX + env.owner.toLowerCase(), bytesToB64(derivedMaster));
        }

        await renderDecryptedBody(container, env, dekBytes, unlockedByMaster && Boolean(rememberCheckbox?.checked));
      } catch {
        errEl.textContent = "Failed to decrypt content.";
        submit.disabled = false;
        submit.textContent = "Unlock";
      }
    });

    box.appendChild(form);
    container.appendChild(box);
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

    // 1. Try #k=... fragment key
    const fragKey = getFragmentKey();
    if (fragKey) {
      try {
        const dekBytes = b64UrlToBytes(fragKey);
        await renderDecryptedBody(container, env, dekBytes, false);
        return;
      } catch {
        renderUnlockForm(container, env, "The key in this URL is invalid or incomplete.");
        return;
      }
    }

    // 2. Try saved MasterKey in localStorage
    if (env.master_slot && env.owner) {
      const saved = localStorage.getItem(MASTER_STORAGE_PREFIX + env.owner.toLowerCase());
      if (saved) {
        try {
          const mkKey = await importAesKey(b64ToBytes(saved));
          const raw = await aesGcmDecrypt(
            mkKey,
            b64ToBytes(env.master_slot.iv),
            b64ToBytes(env.master_slot.ct)
          );
          await renderDecryptedBody(container, env, new Uint8Array(raw), true);
          return;
        } catch {
          // Saved key didn't match; fall back to unlock form
        }
      }
    }

    // 3. Render password unlock UI
    renderUnlockForm(container, env, "");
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
