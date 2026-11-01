// Runs before every document of the content WebView. It marks the page as being
// inside the client, keeps links that leave the panel out of the app window,
// and reports what the title bar needs. Everything it sends is checked against
// the window's panel origin on the Go side.
(function () {
  if (window.top !== window) return;
  var local = location.protocol === "about:" || location.protocol === "data:";
  window.__SP_DESKTOP__ = { version: "__VERSION__", windowId: "__WINDOW_ID__", platform: "windows" };
  var post = function (message) {
    try { window.chrome.webview.postMessage(JSON.stringify(message)); } catch (error) { /* WebView is going away */ }
  };
  window.__spDesktopPost = post;
  if (local) return;

  // A new document has no bridge until the panel's app says so again.
  post({ t: "doc" });

  var mark = function () {
    if (document.documentElement) document.documentElement.setAttribute("data-desktop", "windows");
  };
  mark();

  // Links: another origin goes to the system browser, a same-origin new window
  // becomes a real client window.
  var route = function (url) {
    var target;
    try { target = new URL(url, location.href); } catch (error) { return false; }
    if (target.protocol !== "http:" && target.protocol !== "https:") return false;
    if (target.origin !== location.origin) post({ t: "external", url: target.href });
    else post({ t: "window", path: target.pathname + target.search + target.hash });
    return true;
  };
  var nativeOpen = window.open;
  window.open = function (url, name, features) {
    if (url && route(String(url))) return null;
    return nativeOpen.call(window, url, name, features);
  };
  document.addEventListener("click", function (event) {
    if (event.defaultPrevented || !event.target || !event.target.closest) return;
    var link = event.target.closest("a[href]");
    if (!link || link.hasAttribute("download")) return;
    var external = false;
    try { external = new URL(link.href, location.href).origin !== location.origin; } catch (error) { return; }
    if (link.target === "_blank" || external) {
      if (route(link.href)) event.preventDefault();
    }
  }, true);

  // The terminal keeps the keyboard: Go leaves Ctrl+W and friends alone while
  // focus is inside it.
  var inTerminal = false;
  var track = function (event) {
    var node = event.target;
    var now = !!(node && node.closest && node.closest(".xterm, [data-keyboard-surface]"));
    if (now !== inTerminal) {
      inTerminal = now;
      post({ t: "focus", terminal: now });
    }
  };
  document.addEventListener("focusin", track, true);

  // Theme: the title bar follows whatever the page is showing.
  var token = function (style, name, fallback) {
    var value = style.getPropertyValue(name).trim();
    return value ? "hsl(" + value + ")" : fallback;
  };
  var lastTheme = "";
  var sendTheme = function () {
    if (!document.body) return;
    var root = getComputedStyle(document.documentElement);
    var body = getComputedStyle(document.body);
    var rgb = (body.backgroundColor.match(/\d+(\.\d+)?/g) || [243, 241, 236]).slice(0, 3).map(function (part) { return Math.round(Number(part)); });
    var theme = {
      dark: document.documentElement.classList.contains("dark") || (rgb[0] * 0.299 + rgb[1] * 0.587 + rgb[2] * 0.114) < 110,
      bg: token(root, "--background", body.backgroundColor),
      bar: token(root, "--rail", body.backgroundColor),
      fg: token(root, "--foreground", body.color),
      muted: token(root, "--muted-foreground", body.color),
      border: token(root, "--border", "rgba(127,127,127,.25)"),
      primary: token(root, "--primary", ""),
      surface: token(root, "--card", body.backgroundColor),
      hover: token(root, "--rail-2", "rgba(127,127,127,.15)"),
      bgRGB: rgb,
    };
    var text = JSON.stringify(theme);
    if (text !== lastTheme) {
      lastTheme = text;
      post({ t: "theme", theme: theme });
    }
  };

  var sendPage = function () {
    post({
      t: "page",
      title: document.title,
      badGateway: /^(502|503|504)\b/.test(document.title),
    });
  };
  var ready = function () {
    mark();
    // Scrollbars the width of a desktop app's, on every panel page.
    var style = document.createElement("style");
    style.textContent = "::-webkit-scrollbar{width:10px;height:10px}::-webkit-scrollbar-thumb{border:2px solid transparent;background-clip:padding-box;border-radius:8px;background-color:rgba(127,127,127,.42)}::-webkit-scrollbar-track{background:transparent}";
    document.head.appendChild(style);
    sendPage();
    sendTheme();
    var titleNode = document.querySelector("title");
    if (titleNode) new MutationObserver(sendPage).observe(titleNode, { childList: true, characterData: true, subtree: true });
    new MutationObserver(sendTheme).observe(document.documentElement, { attributes: true, attributeFilter: ["class", "style", "data-palette", "data-theme"] });
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", ready, { once: true });
  else ready();
})();
