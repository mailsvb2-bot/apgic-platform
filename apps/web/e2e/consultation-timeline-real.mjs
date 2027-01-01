import assert from "node:assert/strict";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {chromium} from "@playwright/test";
import {readConsultationTimeline} from "../../mobile/src/consultation-journey-client.ts";
import {consultationTimelineFactLabel} from "../../../packages/contracts/src/consultation-timeline.ts";

const api=process.env.APGIC_TIMELINE_ORIGIN, f=JSON.parse(process.env.APGIC_TIMELINE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native={baseURL:api,sessionCookie:f.ownerCookie,expectedIdentity:f.owner};
const timeline=await readConsultationTimeline(native,f.booking);
assert.equal(timeline.booking_state,"COMPLETED");assert.equal(timeline.consultation_state,"COMPLETED");
assert.equal(timeline.recovery[0].action,"FALLBACK_PROVIDER");
assert.ok(timeline.facts.some(x=>consultationTimelineFactLabel(x)==="Связь восстановлена"));
await assert.rejects(readConsultationTimeline({...native,sessionCookie:f.foreignCookie},f.booking),/CONSULT_SESSION_REQUIRED/);
await assert.rejects(readConsultationTimeline({baseURL:api,sessionCookie:f.foreignCookie},f.booking),/CONSULT_NOT_FOUND/);
console.log("REAL_SIGNED_NATIVE_CONSULTATION_TIMELINE_OK");

const web=await startOwnedNext({api,readyPath:"/bookings/"+f.booking,prefix:"apg-consultation-timeline-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  let releaseStall;const stalled=new Promise(resolve=>{releaseStall=resolve;});
  try{
   const setCookie=async value=>{const split=value.indexOf("=");await context.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(f.ownerCookie);
   let canonicalWrites=0;
   await context.route("**/*",route=>{
    const url=new URL(route.request().url());
    if(url.origin!==tlsBase)return route.abort();
    if(url.pathname.startsWith("/v1/")&&route.request().method()!=="GET")canonicalWrites++;
    return route.continue();
   });
   const page=await context.newPage();await page.goto(tlsBase+"/bookings/"+f.booking);
   const panel=page.getByRole("region",{name:"Хронология сеанса"});
   const read=panel.getByRole("button",{name:"Проверить историю сеанса"});
   await read.click();await panel.getByText("Связь восстановлена",{exact:false}).waitFor();await panel.getByText("Резервный медиапровайдер",{exact:false}).waitFor();
   assert.equal(await panel.getByText("provider-evidence/",{exact:false}).count(),0);
   let stalledReads=0;
   await page.route("**/v1/consultations/"+f.booking+"/timeline",async route=>{
    const response=await route.fetch({maxRedirects:0});assert.equal(response.status(),200);
    stalledReads++;await stalled;await route.abort("failed").catch(()=>{});
   },{times:1});
   await read.click();
   // This is a real signed 200 response held open after the read. The
   // deadline must return a retryable state without another manual reset.
   await panel.getByText("Не удалось проверить историю на сервере. Повторите запрос.",{exact:true}).waitFor({timeout:14000});
   assert.equal(stalledReads,1);assert.equal(await read.isEnabled(),true);
   assert.equal(await panel.getByText("Связь восстановлена",{exact:false}).count(),0);
   await read.click();await panel.getByText("Связь восстановлена",{exact:false}).waitFor();
   console.log("REAL_SIGNED_WEB_CONSULTATION_TIMELINE_STALL_RECOVERY_OK",width);

   let release,received;const delayed=new Promise(r=>{release=r});const waiting=new Promise(r=>{received=r});
   await page.route("**/v1/consultations/"+f.booking+"/timeline",async route=>{
    const response=await route.fetch({maxRedirects:0});assert.equal(response.status(),200);received();await delayed;await route.fulfill({response});
   },{times:1});
   await read.click();await waiting;
   await setCookie(f.foreignCookie);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   release();
   // The current booking owner now invalidates its entire private view on a
   // session change. Preserve the visibility assertion at that owner boundary,
   // then confirm the same signed browser GET cannot read the old timeline.
   await page.getByText("Запись не найдена или не принадлежит вашему аккаунту.",{exact:true}).waitFor();
   await panel.waitFor({state:"detached"});
   assert.equal(await page.getByText("Связь восстановлена",{exact:false}).count(),0);
   const other=await context.request.get(tlsBase+"/v1/consultations/"+f.booking+"/timeline",{maxRedirects:0});
   assert.equal(other.status(),404);
   assert.equal(canonicalWrites,0);
   console.log("REAL_SIGNED_WEB_CONSULTATION_TIMELINE_OK",width);
  }finally{releaseStall();await context.close()}
 }}finally{await browser.close()}
}finally{await web.close()}
