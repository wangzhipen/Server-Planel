/** Copies text even on plain-HTTP origins, where navigator.clipboard does
 * not exist (it is only provided to HTTPS and localhost pages). */
export async function copyText(value: string) {
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(value);
    return;
  }
  // A modal dialog traps focus: a textarea outside it cannot be selected, so
  // execCommand would copy nothing. Put it inside the dialog that is open.
  const previous = document.activeElement as HTMLElement | null;
  const host = previous?.closest<HTMLElement>("[role=dialog],[role=alertdialog]") ?? document.querySelector<HTMLElement>("[role=dialog][data-state=open],[role=alertdialog][data-state=open]") ?? document.body;
  const area = document.createElement("textarea");
  area.value = value;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.top = "0";
  area.style.left = "0";
  area.style.opacity = "0";
  host.appendChild(area);
  area.focus();
  area.select();
  area.setSelectionRange(0, value.length);
  const ok = document.execCommand("copy");
  area.remove();
  previous?.focus?.();
  if (!ok) throw new Error("copy failed");
}
