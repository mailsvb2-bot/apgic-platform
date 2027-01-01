import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
const api=process.env.APGIC_LIVE_ORGANIZER_ORIGIN,fixture=JSON.parse(process.env.APGIC_LIVE_ORGANIZER_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/organization/live-events",prefix:"apg-organizer-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();await page.goto(tlsBase+"/organization/live-events");
   const select=page.getByRole("combobox",{name:"Организация",exact:true});await select.waitFor();await select.selectOption(fixture.org);
   const card=(id)=>page.locator("li.live-event-card").filter({has:page.locator('a[href="/live-events/'+id+'"]')});
   const event=card(fixture.event);try{await event.waitFor()}catch(error){console.log("ORGANIZER_SYNTHETIC_PAGE",await page.locator("main").innerText());throw error}
   await event.getByRole("button",{name:"Управление участниками"}).click();
   await event.getByText(fixture.attendee,{exact:true}).waitFor();
   await event.getByRole("button",{name:"Войти ведущим"}).click();
   await event.getByRole("button",{name:"Открыть групповую медиасессию ведущего"}).waitFor();
   // Only synthetic local grant; verify fresh signed read and explicit
   // open without navigating or exposing a persistent DOM URL.
   assert.equal(await page.locator('a[href*="ucr_join"]').count(),0);
   await page.evaluate(()=>document.addEventListener("click",event=>{const link=event.target;if(link instanceof HTMLAnchorElement&&link.href.includes("join.invalid/room#ucr_join=")){event.preventDefault();document.body.dataset.syntheticHostOpen="yes";}},true));
   await event.getByRole("button",{name:"Открыть групповую медиасессию ведущего"}).click();
   await page.locator('body[data-synthetic-host-open="yes"]').waitFor();
   await event.getByRole("button",{name:"Войти ведущим"}).click();
   await event.getByRole("button",{name:"Открыть групповую медиасессию ведущего"}).waitFor();
   await select.selectOption(fixture.secondOrg);await card(fixture.secondEvent).waitFor();
   assert.equal(await event.count(),0);assert.equal(await page.getByText(fixture.attendee,{exact:true}).count(),0);
   assert.equal(await page.getByRole("button",{name:"Открыть групповую медиасессию ведущего"}).count(),0);
   await select.selectOption(fixture.org);await event.waitFor();
   let release,seen;const delayed=new Promise(r=>release=r),received=new Promise(r=>seen=r);
   await page.route("**/v1/live-events/"+fixture.event+"/participants/owner-v1",async route=>{const response=await route.fetch();seen();await delayed;await route.fulfill({response});});
   await event.getByRole("button",{name:"Управление участниками"}).click();await received;
   await select.selectOption(fixture.secondOrg);await card(fixture.secondEvent).waitFor();release();
   await page.waitForTimeout(300);
   assert.equal(await page.getByText(fixture.attendee,{exact:true}).count(),0);
   await setCookie(fixture.other);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await card(fixture.foreignEvent).waitFor();
   assert.equal(await card(fixture.secondEvent).count(),0);assert.equal(await event.count(),0);
   // Lose the first POST acknowledgment after actual local PostgreSQL commit;
   // explicit retry uses the same canonical mutation key and returns one draft.
   const keys=[];
   await page.route("**/v1/organizations/"+fixture.foreignOrg+"/live-events/owner-v1",async route=>{
    if(route.request().method()!=="POST")return route.continue();
    keys.push(route.request().headers()["idempotency-key"]);
    if(keys.length===1){const response=await route.fetch();assert.equal(response.status(),201);return route.abort("failed");}
    return route.continue();
   });
   const title="Organizer lost acknowledgement "+width;
   await page.getByLabel("Название",{exact:true}).fill(title);
   await page.getByLabel("Начало",{exact:true}).fill(new Date(Date.now()+24*60*60*1000).toISOString().slice(0,16));
   const create=page.getByRole("button",{name:"Создать черновик"});await create.click();
   await page.locator(".live-events-panel [role=alert]").waitFor();await page.getByRole("button",{name:"Проверить создание черновика",exact:true}).click();
   await page.getByText(`Черновик «${title}» создан и сохранён.`,{exact:true}).waitFor();
   assert.equal(keys.length,2);assert.equal(keys[0],keys[1]);
   await page.getByRole("heading",{name:title,exact:true}).waitFor();assert.equal(await page.getByRole("heading",{name:title,exact:true}).count(),1);
   console.log("REAL_WEB_LIVE_ORGANIZER_SCOPE_AND_DRAFT_REPLAY_OK",width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
