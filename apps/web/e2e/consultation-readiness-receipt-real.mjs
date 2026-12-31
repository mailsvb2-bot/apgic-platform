import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";

const api=process.env.APGIC_READINESS_ORIGIN, fixtures=JSON.parse(process.env.APGIC_READINESS_FIXTURES||"[]");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.equal(fixtures.length,2);
const web=await startOwnedNext({api,readyPath:"/specialist/consultations/"+fixtures[0].booking,prefix:"apg-readiness-receipt-"});
const {tlsBase}=web;
try {
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try {for(const [n,width] of [390,1440].entries()){
  const f=fixtures[n], context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try {
   const split=f.cookie.indexOf("=");await context.addCookies([{name:f.cookie.slice(0,split),value:f.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await context.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const page=await context.newPage();let writes=0,readbacks=0,receipt=null,joinCalls=0;
   page.on("request",r=>{if(r.url().endsWith("/consultations/"+f.booking+"/join"))joinCalls++;});
   await page.route("**/v1/consultations/"+f.booking+"/ready",async route=>{
     const response=await route.fetch({maxRedirects:0});assert.equal(response.status(),200);
     const data=await response.json();assert.equal(data.booking_id,f.booking);assert.equal(data.role,"SPECIALIST");assert.ok(data.client_ready_at);
     if(route.request().method()==="POST"){writes++;assert.ok(data.specialist_ready_at);receipt=data.specialist_ready_at;await route.abort("failed");return;}
     if(receipt){readbacks++;assert.equal(data.specialist_ready_at,receipt);}else assert.equal(data.specialist_ready_at,undefined);
     await route.fulfill({response});
   });
   await page.goto(tlsBase+"/specialist/consultations/"+f.booking);
   const panel=page.getByRole("region",{name:"Готовность участников и личный отклик"});
   await panel.getByRole("button",{name:"Я готов",exact:true}).click();
   await panel.getByText("Готовность обеих сторон подтверждена сервером. Можно запросить вход в комнату.",{exact:true}).waitFor();
   await panel.getByRole("button",{name:"Получить вход в консультацию"}).waitFor();
   assert.equal(writes,1);assert.ok(readbacks>=1);assert.equal(joinCalls,0);
   await page.reload();await panel.getByRole("button",{name:"Получить вход в консультацию"}).waitFor();
   assert.equal(writes,1);assert.ok(readbacks>=2);assert.equal(joinCalls,0);
   console.log("REAL_SIGNED_READINESS_LOST_ACK_OK",width,"post="+writes,"readback="+readbacks,"joins="+joinCalls);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
