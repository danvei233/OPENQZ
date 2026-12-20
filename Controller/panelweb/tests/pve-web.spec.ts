import { expect, test } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

test.use({channel: "msedge"});

test("PVE Web uses the isolated relay and a document-local PVE ticket", async ({ page }) => {
  const panel = "https://master.test/host-console/8/";
  const key = "a".repeat(64), pveKey = "b".repeat(64);
  const relay = panel + "assets/" + pveKey + "/integrations/pve/";
  const shim = readFileSync(resolve("../internal/pve/web_proxy.js"), "utf8");
  const plugin = {
    package:"com.openqz.pve.web-proxy", id: 7, name:"PVE Web 管理", status:"running", enabled:true,
    types:["plugin"], routes:[], functions:[], version:"1", web_revision:"fixture",
    web_pages:[{id:"manage", title:"PVE Web 管理", entry:"proxy.mjs", module:"./PVEWeb"}],
    sidebar:[{page:"manage", label:"PVE Web 管理"}],
  };
  await page.route(panel+"**", async route => {
    const req = route.request();
    const path = req.url().slice(panel.length);
    if (path === "api/v1/status") return route.fulfill({json:{platform:"linux/amd64"}});
    if (path === "api/v1/plugins") return route.fulfill({json:[plugin]});
    if (path.startsWith("api/v1/")) return route.fulfill({json:[]});
    if (path === "asset-key") return route.fulfill({json:{key,pveKey}});
    if (req.url() === relay) {
      const policy = `sandbox allow-scripts allow-forms allow-downloads; frame-ancestors 'self'; default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' ${relay}; connect-src ${relay}; base-uri ${relay}; form-action ${relay}`;
      return route.fulfill({contentType:"text/html",headers:{"content-security-policy":policy},body:`<base href="${relay}"><script>${shim}</script>
        <body><script>
          document.cookie="PVEAuthCookie=PVE%3Atest; path=/; Secure";
          localStorage.setItem("fixture", "ok");
          const xhr = new XMLHttpRequest();
          xhr.open("PUT", "/api2/extjs/fixture");
          xhr.setRequestHeader("CSRFPreventionToken", "fixture-csrf");
          xhr.onload=()=>{document.body.textContent=xhr.responseText + localStorage.getItem("fixture");};
          xhr.send("cores=2");
        </script></body>`});
    }
    if (req.url() === relay + "api2/extjs/fixture") {
      const headers = {"access-control-allow-origin":"null","access-control-allow-headers":"X-OpenQZ-PVE-Ticket, CSRFPreventionToken","access-control-allow-methods":"PUT"};
      if (req.method() === "OPTIONS") return route.fulfill({status:204, headers});
      expect(req.headers()["x-openqz-pve-ticket"]).toBe("PVE%3Atest");
      expect(req.headers()["csrfpreventiontoken"]).toBe("fixture-csrf");
      expect(req.headers().origin).toBe("null");
      expect(req.postData()).toBe("cores=2");
      return route.fulfill({headers, body:"ticket-"});
    }
    return route.fulfill({path:resolve("dist", path || "index.html")});
  });
  await page.goto(panel);
  await page.getByRole("button", {name:"PVE Web 管理"}).first().click();
  await expect(page.frameLocator(".plugin-frame").locator("body")).toHaveText("ticket-ok");
  expect(await page.evaluate(() => document.cookie)).not.toContain("PVEAuthCookie");
});

test("PVE can cancel edits or save the same rule ID without losing precision", async ({page}) => {
  const source = readFileSync(resolve("../internal/hypervpanel/dashboard.mjs"), "utf8");
  await page.route("http://panel.test/**", route => route.request().url().endsWith(".mjs")
    ? route.fulfill({contentType:"text/javascript",body:"const pveMode = true;\n"+source.replaceAll("__SECTION__", '"web-site"')})
    : route.fulfill({contentType:"text/html", body:`<main></main><script type="module">
      import { get } from "/web.mjs";
      const plugin = (await get("./Actions"))();
      plugin.mount(document.querySelector("main"), {call: async (name,input) => {
        if (name === "pageQuery" && input.operation === "listInstances") return [{id:"77",name:"linux"}];
        if (name === "pageQuery") return [{id:"9007199254740999",name:"one",guestPort:8080,hostPort:9191}];
        if (name === "startOperation") { window.sent = input; return {taskId:"91"}; }
        if (name === "operationStatus") return {state:"succeeded"};
        throw new Error(name);
      }});
    </script>`}));
  await page.goto("http://panel.test/");
  await page.getByLabel("虚拟机").selectOption("77");
  const edit = page.getByRole("button", {name:"编辑", exact:true});
  await edit.click();
  await expect(page.getByLabel("来宾 TCP 端口")).toHaveValue("8080");
  await page.getByRole("button", {name:"取消编辑"}).click();
  await expect(page.getByLabel("网站域名 / TCP 服务名称")).toHaveValue("");
  await edit.click();
  await page.getByLabel("来宾 TCP 端口").fill("8081");
  await page.getByRole("button", {name:"保存修改"}).click();
  expect(await page.evaluate(() => Reflect.get(window,"sent"))).toEqual({
    operation:"updateWebForward",instanceId:"77",params:{id:"9007199254740999",name:"one",guestPort:8081,hostPort:9191},
  });
});
