// Product terminal actions shared by delivery diagnostics; no SSH side channel.
export async function openGuestTerminal(page, base, hostId) {
  await page.goto(`${base}/app/hosts/${hostId}/terminal`);
  const opened = page.waitForEvent("websocket", { timeout: 25000, predicate: (socket) => {
    const url = new URL(socket.url());
    return url.pathname === "/ws/v8/terminal" && url.searchParams.get("hostId") === hostId;
  } });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await opened;
  const terminal = page.getByRole("application", { name: /终端输出|terminal output/i });
  await terminal.waitFor({ timeout: 25000 });
  return terminal;
}

export async function runGuestTerminal(page, terminal, command, timeout = 60000) {
  const marker = `__VMLAB_RESULT_${Date.now().toString(36)}__`;
  await terminal.click();
  await page.keyboard.type(`${command}; __vmrc=$?; printf '\\n${marker}:%s\\n' "$__vmrc"`, { delay: 2 });
  await page.keyboard.press("Enter");
  const handle = await page.waitForFunction((marker) => (document.querySelector(".xterm-rows")?.innerText || "").split(/\r?\n/).map((line) => line.trim()).find((line) => new RegExp("^" + marker + ":-?[0-9]+$").test(line)), marker, { timeout });
  const exitCode = Number((await handle.jsonValue()).slice(marker.length + 1));
  if (!Number.isInteger(exitCode)) throw new Error("terminal result marker is invalid");
  const lines = (await page.locator(".xterm-rows").innerText()).split(/\r?\n/);
  const end = lines.findIndex((line) => new RegExp("^" + marker + ":-?[0-9]+$").test(line.trim()));
  const previous = lines.slice(0, end).map((line, index) => line.trim().startsWith("__VMLAB_RESULT_") ? index : -1).filter((index) => index >= 0).at(-1);
  const output = lines.slice(Math.max((previous ?? -1) + 1, end - 16), end).join("\n");
  return { exitCode, output };
}
