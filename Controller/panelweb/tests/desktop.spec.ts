import { expect, test } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

test.use({ channel: "msedge" });

test("主控映射的控制台沿用原地址，只展示远程操作", async ({page})=>{
  const url = "https://panel.example.com/nodes/8/panel/";
  await page.route(url+"**", route=>{
    const path = route.request().url().slice(url.length);
    if (path === "api/v1/status") return route.fulfill({json:{platform:"windows/amd64"}});
    if (path.startsWith("api/v1/")) return route.fulfill({json:[]});
    return route.fulfill({path:resolve("dist",path || "index.html")});
  });
  await page.goto(url);
  await expect(page.locator(".rail-host")).toContainText("windows/amd64");
  await expect(page.getByRole("button",{name:/解绑|卸载服务|生成配对码/})).toHaveCount(0);
});

test("本机引导、复制、控制台、主控踢出和本机解绑", async ({ page, context }) => {
  const origin = "http://wails.localhost";
  await context.grantPermissions(["clipboard-read","clipboard-write"], {origin});
  const html = readFileSync(resolve("dist/index.html"), "utf8").replace("<head>", '<head><meta name="openqz-desktop" content="local">');
  const paired = { hostId: 8, origin: "https://panel.example.com", running: true, ready: true, busy: "" };
  const fresh = { hostId: 0, running: false, busy: "" };
  let state: object = fresh;
  const commands: string[] = [];
  await page.route(`${origin}/**`, async route => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path === "/") return route.fulfill({ contentType: "text/html", body: html });
    if (path === "/state") return route.fulfill({ json: state });
    if (path.startsWith("/assets/") || path === "/ice.svg") return route.fulfill({path: resolve("dist"+path)});
    if (path === "/panel/api/v1/status") return route.fulfill({json:{platform:"windows/amd64"}});
    if (path.startsWith("/panel/api/v1/")) return route.fulfill({json:[]});
    if (req.method() !== "POST") return route.fulfill({status: 404});
    expect(req.headers().origin).toBe(origin);
    expect(req.headers()["content-type"]).toBe("application/json");
    commands.push(path);
    if (path === "/pair") {
      expect(req.postDataJSON().origin).toBe(paired.origin);
      state = {...fresh, busy:"pair", code:"012345", deadline:Date.now()+300_000};
    }
    if (path === "/unbind") state = fresh;
    await route.fulfill({status:202});
  });
  await page.setViewportSize({width:960, height:600});
  await page.goto(origin);
  const generate = page.getByRole("button", {name:"生成配对码",exact:true});
  await expect(generate).toHaveAttribute("data-slot","button");
  await expect(page.getByLabel("主控地址")).toHaveAttribute("data-slot","input");
  await page.getByLabel("浅色").click();
  await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  const primary = await page.evaluate(()=>{
    const sample = document.createElement("div");
    sample.style.backgroundColor = "var(--primary)";
    document.body.append(sample);
    const color = getComputedStyle(sample).backgroundColor;
    sample.remove();
    return color;
  });
  await expect(generate).toHaveCSS("background-color",primary);
  await page.getByLabel("暗色").click();
  await page.mouse.move(0,0);
  if (process.env.OPENQZ_SCREENSHOTS) await page.screenshot({path:"../../docs/images/hyperv-connect.png", animations:"disabled"});
  await page.getByLabel("主控地址").fill(paired.origin);
  await generate.click();
  await expect(page.locator("#code")).toHaveText("012345");
  if (process.env.OPENQZ_SCREENSHOTS) await page.screenshot({path:"../../docs/images/hyperv-code.png", animations:"disabled"});
  await page.getByRole("button", {name:"复制配对码"}).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("012345");
  await page.getByLabel("浅色").click();
  state = paired;
  const panel = page.locator(".rail-host").getByText("windows/amd64");
  await expect(panel).toBeVisible();
  await expect(page.locator(".bar-end #unbind")).toHaveAttribute("data-slot","button");
  await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  await expect(page.getByRole("button",{name:"扫描插件"})).toHaveCSS("background-color",primary);
  await page.reload();
  await expect(panel).toBeVisible();
  state = fresh;
  await expect(generate).toBeVisible();
  await expect(panel).not.toBeAttached();
  await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  await page.setViewportSize({width:660, height:560});
  expect(await page.evaluate(() => document.body.scrollWidth)).toBeLessThanOrEqual(660);
  state = paired;
  await expect(page.locator("#unbind")).toBeVisible();
  expect(await page.evaluate(() => document.body.scrollWidth)).toBeLessThanOrEqual(660);
  await page.getByRole("button",{name:"解绑",exact:true}).click();
  await page.getByRole("button",{name:"确认解绑"}).click();
  await expect(generate).toBeVisible();
  await page.getByRole("button",{name:"卸载服务"}).click();
  await page.getByRole("button",{name:"取消",exact:true}).click();
  expect(commands).toEqual(["/pair","/unbind"]);
});
