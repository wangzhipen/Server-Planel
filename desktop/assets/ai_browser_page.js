// The AI browser's page reader (DA2). Each call is one expression the client
// evaluates in the page: __spAI.snapshot() lists what is on the screen with a
// number for every element the assistant can act on; the others find such
// an element again, by that number or by its text.
(() => {
  if (window.__spAI) return;
  const interactive = "a[href],button,input,select,textarea,summary,[role=button],[role=link],[role=checkbox],[role=radio],[role=tab],[role=menuitem],[role=switch],[role=option],[role=combobox],[role=textbox],[contenteditable=''],[contenteditable=true],[onclick],[tabindex]:not([tabindex='-1'])";
  const clean = (text, max) => String(text || "").replace(/\s+/g, " ").trim().slice(0, max || 80);
  const visible = (element) => {
    const box = element.getBoundingClientRect();
    if (box.width <= 0 || box.height <= 0) return false;
    const style = getComputedStyle(element);
    return style.visibility !== "hidden" && style.display !== "none" && Number(style.opacity) !== 0;
  };
  const roleOf = (element) => {
    const role = element.getAttribute("role");
    if (role) return role;
    const tag = element.tagName.toLowerCase();
    if (tag === "a") return "link";
    if (tag === "select") return "combobox";
    if (tag === "textarea") return "textbox";
    if (tag === "summary") return "button";
    if (tag === "input") {
      const type = (element.getAttribute("type") || "text").toLowerCase();
      if (["checkbox", "radio"].includes(type)) return type;
      if (["button", "submit", "reset", "image"].includes(type)) return "button";
      if (type === "file") return "file";
      if (type === "range") return "slider";
      return "textbox";
    }
    if (element.isContentEditable) return "textbox";
    return tag === "button" ? "button" : "clickable";
  };
  const nameOf = (element) => {
    const labelled = element.getAttribute("aria-labelledby");
    const byId = labelled ? labelled.split(/\s+/).map((id) => document.getElementById(id)).filter(Boolean).map((node) => node.innerText).join(" ") : "";
    const label = element.labels && element.labels[0] ? element.labels[0].innerText : "";
    return clean(element.getAttribute("aria-label") || byId || label || (element.tagName === "INPUT" ? "" : element.innerText) || element.getAttribute("placeholder") || element.getAttribute("title") || element.getAttribute("alt") || (element.tagName === "INPUT" && ["button", "submit", "reset"].includes(element.type) ? element.value : "") || element.getAttribute("name") || "");
  };
  const describe = (element, ref) => {
    const role = roleOf(element);
    let line = "[" + ref + "] " + role + ' "' + nameOf(element) + '"';
    const extra = [];
    if (role === "textbox" && element.tagName !== "DIV") {
      const value = element.type === "password" ? (element.value ? "••••" : "") : element.value;
      if (value) extra.push("value=" + JSON.stringify(clean(value, 60)));
      if (element.getAttribute("placeholder") && nameOf(element) !== clean(element.getAttribute("placeholder"))) extra.push("placeholder=" + JSON.stringify(clean(element.getAttribute("placeholder"), 40)));
    }
    if (role === "combobox" && element.tagName === "SELECT") {
      const options = Array.from(element.options).slice(0, 12).map((option) => clean(option.text, 30));
      extra.push("selected=" + JSON.stringify(clean(element.selectedOptions[0] ? element.selectedOptions[0].text : "", 30)));
      extra.push("options=" + JSON.stringify(options) + (element.options.length > 12 ? "…" : ""));
    }
    if ((role === "checkbox" || role === "radio" || role === "switch") && ("checked" in element ? element.checked : element.getAttribute("aria-checked") === "true")) extra.push("checked");
    if (element.disabled || element.getAttribute("aria-disabled") === "true") extra.push("disabled");
    if (role === "link" && element.getAttribute("href") && !element.getAttribute("href").startsWith("javascript:")) extra.push("href=" + clean(element.getAttribute("href"), 80));
    if (element.getAttribute("aria-expanded")) extra.push("expanded=" + element.getAttribute("aria-expanded"));
    if (extra.length) line += " (" + extra.join(", ") + ")";
    return line;
  };
  const skipped = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "SVG", "HEAD", "META", "LINK"]);
  window.__spAI = {
    snapshot(maxChars) {
      const limit = maxChars || 14000;
      document.querySelectorAll("[data-sp-ref]").forEach((element) => element.removeAttribute("data-sp-ref"));
      const lines = [];
      let size = 0;
      let refs = 0;
      let truncated = false;
      const push = (line) => {
        if (truncated) return;
        if (size + line.length > limit) { truncated = true; return; }
        lines.push(line);
        size += line.length + 1;
      };
      const walk = (element, depth) => {
        if (truncated || skipped.has(element.tagName.toUpperCase())) return;
        if (element !== document.body && !visible(element) && getComputedStyle(element).display !== "contents") return;
        const indent = "  ".repeat(Math.min(depth, 8));
        if (element.matches(interactive)) {
          refs++;
          element.setAttribute("data-sp-ref", String(refs));
          push(indent + describe(element, refs));
          if (element.tagName !== "DETAILS" && element.tagName !== "LABEL") return;
        }
        const heading = /^H([1-6])$/.exec(element.tagName);
        if (heading) {
          push(indent + "#".repeat(Number(heading[1])) + " " + clean(element.innerText, 160));
          return;
        }
        if (element.tagName === "IMG" && element.getAttribute("alt")) push(indent + "img " + JSON.stringify(clean(element.getAttribute("alt"), 80)));
        let own = "";
        for (const node of element.childNodes) if (node.nodeType === 3) own += node.textContent;
        own = clean(own, 200);
        if (own.length > 1) push(indent + own);
        const nextDepth = own.length > 1 || ["UL", "OL", "TABLE", "FORM", "NAV", "DIALOG", "MAIN", "SECTION"].includes(element.tagName) ? depth + 1 : depth;
        for (const child of element.children) walk(child, nextDepth);
        if (element.shadowRoot) for (const child of element.shadowRoot.children) walk(child, nextDepth);
      };
      if (document.body) walk(document.body, 0);
      const dialog = document.querySelector("dialog[open],[role=dialog],[aria-modal=true]");
      return { url: location.href, title: document.title, refs, truncated, dialog: Boolean(dialog && visible(dialog)), scroll: { y: Math.round(scrollY), height: document.documentElement.scrollHeight, view: innerHeight }, text: lines.join("\n") };
    },
    find(ref, text) {
      let element = null;
      if (ref) element = document.querySelector('[data-sp-ref="' + String(ref).replace(/"/g, "") + '"]');
      if (!element && text) {
        const wanted = clean(text, 200).toLowerCase();
        const candidates = Array.from(document.querySelectorAll(interactive)).filter(visible);
        element = candidates.find((node) => nameOf(node).toLowerCase() === wanted) || candidates.find((node) => nameOf(node).toLowerCase().includes(wanted)) || null;
      }
      return element;
    },
    locate(ref, text) {
      const element = this.find(ref, text);
      if (!element) return null;
      element.scrollIntoView({ block: "center", inline: "center" });
      const box = element.getBoundingClientRect();
      const x = box.left + box.width / 2;
      const y = box.top + box.height / 2;
      const top = document.elementFromPoint(x, y);
      return { x, y, name: nameOf(element), role: roleOf(element), covered: Boolean(top && top !== element && !element.contains(top) && !top.contains(element)), disabled: Boolean(element.disabled) };
    },
    focus(ref, text, clear) {
      const element = this.find(ref, text);
      if (!element) return null;
      element.scrollIntoView({ block: "center" });
      element.focus();
      if (clear) {
        if ("select" in element && typeof element.select === "function") element.select();
        else if (element.isContentEditable) document.execCommand("selectAll");
      }
      return { name: nameOf(element), role: roleOf(element), focused: document.activeElement === element || element.contains(document.activeElement) };
    },
    choose(ref, text, value) {
      const element = this.find(ref, text);
      if (!element || element.tagName !== "SELECT") return { error: element ? "not a select" : "not found" };
      const wanted = String(value);
      const option = Array.from(element.options).find((item) => item.value === wanted) || Array.from(element.options).find((item) => clean(item.text, 200) === clean(wanted, 200)) || Array.from(element.options).find((item) => clean(item.text, 200).toLowerCase().includes(clean(wanted, 200).toLowerCase()));
      if (!option) return { error: "no such option", options: Array.from(element.options).slice(0, 30).map((item) => clean(item.text, 40)) };
      element.value = option.value;
      element.dispatchEvent(new Event("input", { bubbles: true }));
      element.dispatchEvent(new Event("change", { bubbles: true }));
      return { selected: clean(option.text, 60) };
    },
    scroll(ref, text, direction, amount) {
      if (ref || text) {
        const element = this.find(ref, text);
        if (!element) return { error: "not found" };
        element.scrollIntoView({ block: "center" });
      } else {
        const step = amount || Math.round(innerHeight * 0.8);
        if (direction === "top") scrollTo(0, 0);
        else if (direction === "bottom") scrollTo(0, document.documentElement.scrollHeight);
        else scrollBy(0, direction === "up" ? -step : step);
      }
      return { y: Math.round(scrollY), height: document.documentElement.scrollHeight, view: innerHeight };
    },
    has(text) {
      return Boolean(document.body && document.body.innerText.toLowerCase().includes(String(text).toLowerCase()));
    },
  };
})();
