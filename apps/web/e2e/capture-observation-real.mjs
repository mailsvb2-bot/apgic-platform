// Local signed PostgreSQL bank capture scheduling proof.
import assert from "node:assert/strict";
import {createHmac} from "node:crypto";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {existsSync,chmodSync} from "node:fs";
import {join} from "node:path";
const api=process.env.APGIC_CAPTURE_OBSERVATION_ORIGIN,data=JSON.parse(process.env.APGIC_CAPTURE_OBSERVATION_DATA||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/finance/operations",prefix:"apg-capture-observation-tls-"});
const {tlsBase}=web;
const state=join(web.tempDir,"operator-state.json");
async function setCookie(context,value){const split=value.indexOf("=");await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);}
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   await setCookie(context,data.session);const page=await context.newPage();await page.goto(tlsBase+"/admin");
   await page.getByRole("button",{name:"Финансы",exact:true}).click();
   const registry=page.getByRole("region",{name:"Реестры платформы"});await registry.getByLabel("Раздел").selectOption("payments");
   await page.locator('a[href="/finance/operations#capture-attempt='+data.attempt+'"]').click();
   const panel=page.getByRole("region",{name:"Доказательства банковской оплаты"});
   const check=panel.getByRole("button",{name:"Проверить доказательства оплаты"});
   await page.waitForFunction(value=>document.getElementById("finance-capture-attempt")?.value===value,data.attempt);
   await check.click();await panel.getByText("Подтвердите личность в общем блоке MFA и повторите проверку.",{exact:true}).waitFor();
   // Exact signed step-up cookie issued by actual TOTP for the same session in Go.
   await setCookie(context,data.step);await check.click();
   await panel.getByText("Подписанное подтверждение оплаты отсутствует",{exact:true}).waitFor();
   const queue=panel.getByRole("button",{name:"Поставить запрос состояния в очередь"});
   if(width===390){await queue.click();await panel.getByText("Опрос поставлен в существующую очередь; это не подтверждает оплату.",{exact:true}).waitFor();}
   await panel.getByText("Запрос уже в существующей очереди. Повторный запуск и ускорение не предусмотрены.",{exact:true}).waitFor();
   assert.equal(await queue.count(),0);assert.equal(await panel.getByText("Подписанное подтверждение оплаты отсутствует",{exact:true}).count(),1);
   const order=await panel.getByText("ID заказа",{exact:true}).locator("xpath=following-sibling::dd[1]").textContent();assert.ok(order);
   await setCookie(context,data.foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByText(order,{exact:true}).waitFor({state:"detached"});await check.click();await panel.getByText("Доступ к доказательствам больше не подтверждён.",{exact:true}).waitFor();
   console.log("REAL_WEB_CAPTURE_OBSERVATION_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
