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
  // Replace WebView2's slow blocking <input type="file"> dialog with the
  // client's pre-warmed native STA dialog + loopback streaming (/ __local/picked/).
  var pendingPicks = {};
  var pickSeq = 0;
  function requestNativePick(input) {
    if (!input || input.disabled || input.hasAttribute("webkitdirectory")) return false;
    var id = "pf-" + (++pickSeq) + "-" + Date.now();
    pendingPicks[id] = input;
    post({ t: "pickFiles", id: id, accept: input.accept || "", multiple: Boolean(input.multiple) });
    return true;
  }
  var origInputClick = HTMLInputElement.prototype.click;
  HTMLInputElement.prototype.click = function () {
    if (this && this.type === "file" && !this.__spNativePick && requestNativePick(this)) return;
    return origInputClick.apply(this, arguments);
  };
  document.addEventListener("click", function (event) {
    if (event.defaultPrevented || !event.target) return;
    var input = null;
    if (event.target.tagName === "INPUT" && event.target.type === "file") {
      input = event.target;
    } else if (event.target.closest) {
      var label = event.target.closest("label");
      if (label) {
        var control = label.control || label.querySelector('input[type="file"]');
        if (control && control.tagName === "INPUT" && control.type === "file") input = control;
      }
    }
    if (input && !input.__spNativePick && requestNativePick(input)) {
      event.preventDefault();
    }
  }, true);
  if (window.chrome && window.chrome.webview) {
    window.chrome.webview.addEventListener("message", function (event) {
      var msg = event && event.data;
      if (typeof msg === "string") { try { msg = JSON.parse(msg); } catch (e) { return; } }
      if (!msg || msg.t !== "pickedFiles" || !msg.id) return;
      var input = pendingPicks[msg.id];
      delete pendingPicks[msg.id];
      if (!input || !Array.isArray(msg.files) || msg.files.length === 0) return;
      Promise.all(msg.files.map(function (meta) {
        return fetch(meta.url, { credentials: "same-origin" })
          .then(function (resp) { if (!resp.ok) throw new Error("read failed"); return resp.blob(); })
          .then(function (blob) { return new File([blob], meta.name, { type: meta.type || blob.type || "application/octet-stream", lastModified: meta.mtime || Date.now() }); });
      })).then(function (files) {
        var dt = new DataTransfer();
        for (var i = 0; i < files.length; i++) dt.items.add(files[i]);
        input.files = dt.files;
        input.dispatchEvent(new Event("input", { bubbles: true }));
        input.dispatchEvent(new Event("change", { bubbles: true }));
      }).catch(function () { /* user cancelled or file unreadable */ });
    });
  }
})();
