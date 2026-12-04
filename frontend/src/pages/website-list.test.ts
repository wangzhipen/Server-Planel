import { describe, expect, it } from "vitest";
import { parseWebsiteList } from "./operations-pages";

describe("website list", () => {
  it("marks sites the K8s module published and keeps older rows working", () => {
    const output = [
      "site\tshop.example.com\t1\t80\t\thttp://10.0.0.5:30080\tserver-panel-shop-example-com.conf\tc1 shop/web",
      "site\tblog.example.com\t1\t80\t/var/www/blog\t\tserver-panel-blog-example-com.conf\t",
      "site\told.example.com\t0\t80\t/var/www/old\t\tserver-panel-old-example-com.conf.disabled",
      "nginx\tinstalled\tactive\t",
    ].join("\n");
    const { sites, nginx } = parseWebsiteList(output);
    expect(nginx?.installed).toBe(true);
    const byDomain = Object.fromEntries(sites.map((site) => [site.domain, site]));
    expect(sites).toHaveLength(3);
    expect(byDomain["shop.example.com"].k8s).toBe("c1 shop/web");
    expect(byDomain["shop.example.com"].proxy).toBe("http://10.0.0.5:30080");
    expect(byDomain["blog.example.com"].k8s).toBeUndefined();
    expect(byDomain["old.example.com"].k8s).toBeUndefined();
  });

  it("reports Apache serving the host instead of only nginx missing", () => {
    const { sites, nginx, apache } = parseWebsiteList(["nginx\tmissing\tunknown\t", "apache\tapache2\tactive\t3"].join("\n"));
    expect(sites).toHaveLength(0);
    expect(nginx?.installed).toBe(false);
    expect(apache).toEqual({ unit: "apache2", vhosts: 3 });
    expect(parseWebsiteList("nginx\tinstalled\tactive\t").apache).toBeUndefined();
  });
});
