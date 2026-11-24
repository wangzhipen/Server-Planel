// Runs before every document in a client window. It names the window and keeps
// links that leave the interface out of it.
(function () {
  if (window.top !== window) return;
  window.__SP_WINDOW_ID__ = "__WINDOW_ID__";
  var post = function (message) {
    try { window.chrome.webview.postMessage(JSON.stringify(message)); } catch (error) { /* WebView is going away */ }
  };
  // Another site goes to the system browser, a page of the interface becomes a
  // client window, and a page only the panel can show opens at the panel.
  var route = function (url) {
    var target;
    try { target = new URL(url, location.href); } catch (error) { return false; }
    if (target.protocol !== "http:" && target.protocol !== "https:") return false;
    var path = target.pathname + target.search + target.hash;
    if (target.origin !== location.origin) post({ t: "external", url: target.href });
    else if (target.pathname === "/app" || target.pathname.indexOf("/app/") === 0) post({ t: "window", path: path.replace(/^\/app/, "") || "/" });
    else post({ t: "panelPage", path: path });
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
  // Desktop-native ergonomic shortcuts (WebView browser accelerators are off).
  document.addEventListener("keydown", function (event) {
    if ((event.ctrlKey || event.metaKey) && !event.altKey) {
      if (event.key === "=" || event.key === "+") {
        event.preventDefault();
        post({ t: "zoomStep", value: 0.1 });
        return;
      }
      if (event.key === "-") {
        event.preventDefault();
        post({ t: "zoomStep", value: -0.1 });
        return;
      }
      if (event.key === "0") {
        event.preventDefault();
        post({ t: "zoomStep", value: 0 });
        return;
      }
    }
    if (event.altKey && !event.ctrlKey && !event.metaKey) {
      if (event.key === "ArrowLeft") {
        event.preventDefault();
        history.back();
        return;
      }
      if (event.key === "ArrowRight") {
        event.preventDefault();
        history.forward();
        return;
      }
    }
    if (event.key === "F5" && !event.ctrlKey && !event.altKey && !event.metaKey) {
      event.preventDefault();
      location.reload();
    }
  });
})();
