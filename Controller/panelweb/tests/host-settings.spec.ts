import { expect, test } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

test.use({ channel: "msedge" });

test("Hyper-V 移除有实例的目录后只读显示，不再提交为新机目录", async ({ page }) => {
  const source = readFileSync(resolve("../internal/hypervpanel/dashboard.mjs"), "utf8");
  await page.route("http://panel.test/**", route => route.request().url().endsWith(".mjs")
    ? route.fulfill({contentType:"text/javascript", body:source.replaceAll("__SECTION__", '"storage"')})
    : route.fulfill({contentType:"text/html; charset=utf-8", body:`<main></main><script type="module">
      import { get } from "/storage.mjs";
      const plugin = (await get("./Settings"))();
      let saved = false;
      plugin.mount(document.querySelector("main"), {call: async (name,input) => {
        if (name === "settings") return {
          storagePools:[{id:"9004",kind:"system",name:"系统盘",locations:saved ? ["E:/fast"] : ["C:/old","E:/fast"]}],
          drainingPaths:saved ? [{poolId:"9004",poolName:"系统盘",path:"C:/old",instances:1}] : []
        };
        if (name === "saveSettings") { saved = true; window.sent = input; return {applied:true}; }
        throw new Error(name);
      }});
    </script>`}));
  await page.goto("http://panel.test/");
  await page.getByLabel(/目录（每行一个/).fill("E:/fast");
  await page.getByRole("button",{name:"保存设置"}).click();
  await expect(page.getByText(/C:\/old（不再新加）/)).toBeVisible();
  await page.getByRole("button",{name:"保存设置"}).click();
  expect(await page.evaluate(() => Reflect.get(window,"sent").storagePools[0].locations)).toEqual(["E:/fast"]);
});

test("PVE 宿主机按 GiB 编辑限额，保存时保持空值和零的区别", async ({page}) => {
  const source = readFileSync(resolve("../internal/hypervpanel/dashboard.mjs"), "utf8");
  await page.route("http://panel.test/**", route => route.request().url().endsWith(".mjs")
    ? route.fulfill({contentType:"text/javascript",headers:{"Access-Control-Allow-Origin":"*"},body:"const pveMode = true;\n"+source.replaceAll("__SECTION__", '"host"')})
    : route.fulfill({contentType:"text/html",headers:{"Content-Security-Policy":"sandbox allow-scripts"},body:`<main></main><script type="module">
      import { get } from "/host-settings.mjs";
      const plugin = (await get("./Settings"))();
      plugin.mount(document.querySelector("main"), {call: async (name,input) => {
        if (name === "readPageSettings") return {platform:"pve",cpu:"256",instances:"0",memoryBytes:"69256347648",networks:[],templateRoots:["/data/old"],stores:[{name:"Ventoy",path:"/unused",content:"iso"}],storagePools:[{id:"9955555555555555555",kind:"system",name:"系统",locations:["/data"]}],provision:{first:200,last:300}};
        if (name === "listMediaMeta") return [{name:"test-guest.qcow2",kind:"image",guestOs:"linux",ref:"test",version:"v1",generation:2,virtualSize:10737418240,status:"incomplete"}];
        if (name === "saveMediaMeta") {window.meta = input; return {};}
        if (name === "capacity") return {instances:{allocated:9},cpu:{physical:16,allocated:36,effectiveLimit:256},memoryBytes:{allocated:53687091200,physical:64000000000,effectiveLimit:69256347648}};
        if (name === "savePageSection") { window.sent = input; return {applied:true}; }
        throw new Error(name);
      }});
    </script>`}));
  await page.goto("http://panel.test/");
  const memory = page.getByLabel(/最大分配内存/);
  await expect(memory).toHaveValue("64.5");
  await expect(page.getByLabel("最大实例数")).toHaveValue("0");
  await expect(page.getByText("Ventoy",{exact:false})).toHaveCount(0);
  await expect(page.getByText(/已分配.*50.*GiB/).first()).toBeVisible();
  await memory.fill("72.25");
  await page.getByLabel("最大分配核心数").fill("");
  await page.getByRole("button", {name:/保存/}).click();
  expect(await page.evaluate(() => Reflect.get(window,"sent"))).toEqual({
    section:"host",values:{instances:"0",cpu:"",memoryBytes:"77577846784"}
  });
  await page.getByText("ISO 与系统模板",{exact:true}).click({timeout:3000});
  const media = page.locator("details").filter({hasText:"ISO 与系统模板"});
  await media.getByLabel(/模板目录/).fill("/data/old\n/data/new");
  await media.getByRole("button",{name:"保存目录"}).click();
  expect(await page.evaluate(() => Reflect.get(window,"sent"))).toEqual({
    section:"media",values:{templateRoots:["/data/old","/data/new"],iso:{}}
  });
  await media.getByRole("button",{name:"补录 meta"}).click();
  await media.getByLabel("显示名称").fill("Windows 11");
  await media.getByLabel("系统类型").selectOption("windows");
  await media.getByLabel("指纹符",{exact:true}).fill("WIN11-ac1bf6");
  await media.getByRole("button",{name:"保存 meta"}).click();
  expect(await page.evaluate(() => Reflect.get(window,"meta"))).toEqual({
    ref:"test",version:"v1",displayName:"Windows 11",systemId:"WIN11-ac1bf6",guestOs:"windows",osType:"windows",
    generation:2,virtualSize:10737418240,tags:[]
  });
  await page.getByText("存储池",{exact:true}).click();
  const pools = page.locator("details").filter({hasText:"存储池目录与限额"});
  await pools.getByRole("button",{name:"添加数据盘池"}).click();
  await pools.getByLabel(/目录（每行一个，可配置多个）/).last().fill("/data2");
  await pools.getByRole("button",{name:"保存设置"}).click();
  expect(await page.evaluate(() => Reflect.get(window,"sent"))).toMatchObject({
    section:"storage",values:{first:200,last:300,storagePools:[
      {id:"9955555555555555555",kind:"system",locations:["/data"]},
      {id:"9955555555555555556",kind:"data",locations:["/data2"]}]}
  });
});

test("PVE 存储管理按逻辑池展示多个目录和实际限额", async ({page}) => {
  const source = readFileSync(resolve("../internal/hypervpanel/dashboard.mjs"), "utf8");
  await page.route("http://panel.test/**", route => route.request().url().endsWith(".mjs")
    ? route.fulfill({contentType:"text/javascript",body:"const pveMode = true;\n"+source.replaceAll("__SECTION__", '"storage"')})
    : route.fulfill({contentType:"text/html; charset=utf-8", body:`<main></main><script type="module">
      import { get } from "/storage.mjs";
      const plugin = (await get("./Overview"))();
      plugin.mount(document.querySelector("main"), {call: async (name,input) => {
        if (name === "settings") return {platform:"pve",storagePools:[{id:"42",kind:"system",name:"系统盘 SSD",reserveBytes:1073741824,limitBytes:107374182400}]};
        if (input.operation === "listStoragePools") return ["/mnt/a","/mnt/b"].map(path=>({poolId:"42",poolName:"系统盘 SSD",path,size:214748364800,used:1073741824,free:213674622976}));
        if (input.operation === "listInstances") return [];
        throw new Error(name);
      }});
    </script>`}));
  await page.goto("http://panel.test/");
  await expect(page.locator(".pool-directory-list > div").first()).toBeVisible();
  await expect(page.getByRole("heading",{name:"系统盘 SSD"})).toHaveCount(1);
  await expect(page.locator(".pool-directory-list > div")).toHaveCount(2);
  await expect(page.getByText(/容量限额 100.*预留 1/)).toBeVisible();
});
