import { describe, expect, it } from "vitest";
import { logLineClass, mainUnitText, unitTemplate } from "./services-unit";

describe("systemd units", () => {
  it("keeps only the unit itself from systemctl cat", () => {
    const text = "# /usr/lib/systemd/system/nginx.service\n[Unit]\nDescription=nginx\n[Service]\nExecStart=/usr/sbin/nginx\n\n# /etc/systemd/system/nginx.service.d/50-server-panel.conf\n[Service]\nRestart=always\n";
    const main = mainUnitText(text);
    expect(main).toContain("ExecStart=/usr/sbin/nginx");
    expect(main).not.toContain("Restart=always");
    expect(main).not.toContain("# /usr");
  });
  it("builds templates", () => {
    const unit = unitTemplate("node", { description: "API", command: "", directory: "/opt/api", user: "www" });
    expect(unit).toContain("ExecStart=/usr/bin/node /opt/app/server.js");
    expect(unit).toContain("WorkingDirectory=/opt/api");
    expect(unit).toContain("User=www");
    expect(unit).toContain("WantedBy=multi-user.target");
  });
  it("colours log lines", () => {
    expect(logLineClass("nginx: [emerg] bind() failed")).toBe("text-destructive");
    expect(logLineClass("WARNING: slow query")).toBe("text-warning");
    expect(logLineClass("started")).toBe("");
  });
});
