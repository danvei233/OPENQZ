import { expect, test, type Page, type Route } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

test.use({ channel:"msedge" });

const base = {
  current:"1.2.0", os:"linux", arch:"amd64", checking:false,
  settings:{source:"auto",channel:"release",auto_check:true},
  sources:[{name:"cnb",latency_ms:20},{name:"github",error:"连接超时",latency_ms:5000}],
  checked_at:"2026-04-05T12:00:00Z", available:true, totp_enabled:false,
  latest:{tag:"v1.2.1", size:1048576, sources:["cnb"],
    notes:"**修复网络问题**\n\n![图片](https://external.test/a.png) [链接](javascript:alert(1)) <iframe src='https://external.test/'></iframe> [说明](https://example.com/)"},
};
const task = {action:"install",version:"v1.2.1",actor:"admin",source:"cnb",started_at:"2026-04-05T12:30:00Z"};

async function panel(page: Page, local: boolean, update: (route: Route, action:string)=>Promise<void>) {
  const origin = local ? "http://wails.localhost/" : "https://master.test/host-console/8/";
  const prefix = local ? "panel/api/v1/" : "api/v1/";
  const html = readFileSync(resolve("dist/index.html"), "utf8");
  await page.route(origin+"**", route=>{
    const path = route.request().url().slice(origin.length);
    if (!path) return route.fulfill({contentType:"text/html",body:local ? html.replace("<head>",'<head><meta name="openqz-desktop" content="local">') : html});
    if (local && path==="state") return route.fulfill({json:{hostId:8,running:true,ready:true,busy:""}});
    if (path===prefix+"status") return route.fulfill({json:{platform:local?"windows/amd64":"linux/amd64"}});
    if (path.startsWith(prefix+"system-update")) return update(route,path.slice((prefix+"system-update").length));
    if (path.startsWith(prefix)) return route.fulfill({json:[]});
    return route.fulfill({path:resolve("dist",path)});
  });
  return origin;
}

test("远程 PVE：绑定验证器、检查更新并在断线后恢复进度，不重复提交", async ({page})=>{
  const writes: string[] = [];
  let status: object = base;
  let restart = 0;
  const origin = await panel(page,false,async (route, action)=>{
    const req = route.request();
    if (!action) {
      if (restart===1) {
        restart++;
        return route.fulfill({status:503,json:{error:"宿主机离线"}});
      }
      if (restart===2) {
        const done = {...task,phase:"success",progress:100};
        status = {...base, current:"1.2.1", totp_enabled:true, available:false, task:done, history:[done]};
      }
      return route.fulfill({json:status});
    }
    writes.push(req.method()+" "+action);
    if (action==="/enroll") {
      expect(req.postDataJSON()).toEqual({});
      return route.fulfill({json:{secret:"TESTONLY"}});
    }
    if (action==="/settings") {
      const settings = {source:"github",channel:"beta",auto_check:false};
      expect(req.postDataJSON()).toEqual({...settings,code:"012345"});
      status = {...base,settings,totp_enabled:true};
    }
    if (action==="/install") {
      expect(req.postDataJSON()).toEqual({version:"v1.2.1",code:"654321"});
      status = {...base,totp_enabled:true,task:{...task,phase:"restarting",progress:90}};
      restart = 1;
    }
    return route.fulfill({json:status});
  });
  await page.goto(origin);
  await expect(page.getByRole("navigation").getByRole("button",{name:/系统更新.*v1.2.1/})).toBeVisible();
  await page.getByRole("button",{name:"切换侧边栏"}).click();
  await page.getByRole("button",{name:"系统更新：v1.2.1",exact:true}).click();
  await expect(page.getByText("连接超时")).toBeVisible();
  await expect(page.getByText("修复网络问题")).toBeVisible();
  await expect(page.locator(".rich-text img, .rich-text iframe, .rich-text script")).toHaveCount(0);
  await expect(page.locator(".rich-text a")).toHaveAttribute("href","https://example.com/");
  const install = page.getByRole("button",{name:"一键更新"});
  await expect(install).toBeDisabled();
  await page.getByRole("button",{name:"绑定身份验证器"}).click();
  await page.getByLabel("更新源",{exact:true}).selectOption("github");
  await page.getByLabel("发布通道",{exact:true}).selectOption("beta");
  await page.getByRole("switch",{name:"自动检查更新"}).click();
  await page.getByRole("button",{name:"获取绑定密钥"}).click();
  await expect(page.getByText("TESTONLY")).toBeVisible();
  await page.getByLabel("身份验证器验证码").fill("012345");
  await page.getByRole("button",{name:"绑定并保存"}).click();
  await expect(page.getByText("TESTONLY")).not.toBeAttached();
  await page.getByRole("button",{name:"检查更新"}).click();
  await expect(page.getByText("发现新版本 v1.2.1。")).toBeVisible();
  await install.click();
  await page.getByLabel("身份验证器验证码").fill("654321");
  await page.getByRole("button",{name:"确认更新"}).click();
  await expect(page.getByRole("progressbar")).toHaveAttribute("value","90");
  await expect(page.getByText(/正在重新连接/)).toBeVisible({timeout:10000});
  await expect(page.getByRole("table",{name:"更新历史"})).toContainText("已完成",{timeout:15000});
  expect(writes).toEqual(["POST /enroll","PUT /settings","POST /check","POST /install"]);
});

test("本机 Hyper-V：保留更新页面，回滚确认校验并展示失败原因", async ({page})=>{
  let calls = 0;
  const origin = await panel(page,true,async (route,action)=>{
    const status = {...base,os:"windows",totp_enabled:true,rollback:"1.1.0"};
    if (!action) return route.fulfill({json:status});
    expect(action).toBe("/rollback");
    expect(route.request().method()).toBe("POST");
    expect(route.request().postDataJSON()).toEqual({version:"1.1.0",code:"123456"});
    calls++;
    return route.fulfill({status:400,json:{error:"动态验证码已使用"}});
  });
  await page.setViewportSize({width:660,height:560});
  await page.goto(origin+"#/system-update");
  await expect(page.getByRole("heading",{name:"系统更新"})).toBeVisible();
  await expect(page.getByText("windows / amd64")).toBeVisible();
  await page.getByRole("button",{name:"回滚至 1.1.0"}).click();
  const code = page.getByLabel("身份验证器验证码");
  const confirm = page.getByRole("button",{name:"确认回滚"});
  await code.fill("12345");
  await expect(confirm).toBeDisabled();
  await code.fill("123456");
  await confirm.click();
  await expect(page.getByRole("alert")).toContainText("动态验证码已使用");
  await expect(code).toHaveValue("");
  await page.getByRole("button",{name:"取消"}).click();
  expect(await page.evaluate(()=>document.body.scrollWidth)).toBeLessThanOrEqual(660);
  expect(calls).toBe(1);
});

test("远程面板：权限不足时不显示受限操作，开发版保留阻止原因", async ({page})=>{
  let denied = true;
  const origin = await panel(page,false, route=>denied
    ? route.fulfill({status:403,json:{error:"无管理权限"}})
    : route.fulfill({json:{...base,totp_enabled:true,blocked:"当前为开发构建",rollback:"1.1.0"}}));
  await page.setViewportSize({width:375,height:720});
  await page.goto(origin+"#/system-update");
  await expect(page.getByRole("alert")).toContainText("无管理权限");
  await expect(page.getByRole("button",{name:"检查更新"})).not.toBeAttached();
  denied = false;
  await page.getByRole("button",{name:"刷新"}).click();
  await expect(page.getByRole("alert")).toContainText("当前为开发构建");
  await expect(page.getByRole("button",{name:"一键更新"})).toBeDisabled();
  await expect(page.getByRole("button",{name:"回滚至 1.1.0"})).toBeDisabled();
  expect(await page.evaluate(()=>document.body.scrollWidth)).toBeLessThanOrEqual(375);
});
