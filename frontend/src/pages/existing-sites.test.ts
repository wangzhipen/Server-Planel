import { describe, expect, it } from "vitest";
import { parseExistingSites } from "./operations-pages";

describe("existing nginx sites", () => {
  it("reads server blocks from nginx -T and skips the panel's own files", () => {
    const config = [
      "# configuration file /etc/nginx/nginx.conf:",
      "http {",
      "    server {",
      "        listen       80 default_server;",
      "        server_name  _;",
      "        root         /usr/share/nginx/html;",
      "        location / { }",
      "    }",
      "    include /etc/nginx/conf.d/*.conf;",
      "}",
      "# configuration file /etc/nginx/conf.d/app.conf:",
      "server {",
      "  listen 8080;",
      "  server_name app.example.com www.example.com;",
      "  location / {",
      "    proxy_pass http://127.0.0.1:3000;",
      "  }",
      "}",
      "# configuration file /etc/nginx/conf.d/server-panel-x.conf:",
      "server { listen 8088; server_name x.local; root /var/www/x; }",
    ];
    const output = "site\tx.local\t1\t8088\t/var/www/x\t\tserver-panel-x.conf\nnginx\tinstalled\tactive\t\n" + config.map((line) => `T\t${line}`).join("\n");
    expect(parseExistingSites(output)).toEqual([
      { names: [], listen: ["80"], root: "/usr/share/nginx/html", proxy: "", file: "/etc/nginx/nginx.conf" },
      { names: ["app.example.com", "www.example.com"], listen: ["8080"], root: "", proxy: "http://127.0.0.1:3000", file: "/etc/nginx/conf.d/app.conf" },
    ]);
  });
});
