import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
import {validEntries,waitlistNoticeText} from "../../../packages/contracts/src/client-waitlist.ts";
const api=process.env.APGIC_WAITLIST_NOTICE_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_WAITLIST_NOTICE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=async(actor,identity)=>{
 const res=await readPersonalSessionJSON({baseURL:api,sessionCookie:actor},"/v1/client/waitlist",{headers:{"X-Waitlist-Identity":identity}},()=>true);
 assert.equal(res.status,200);assert.equal(validEntries(res.value,identity),true);return res.value;
};
const owner=await native(fixture.owner,fixture.ownerID),foreign=await native(fixture.foreign,fixture.foreignID);
assert.equal(owner.entries[0].request.availability_notice.notice_id,fixture.intent);
assert.equal(owner.entries[0].status,"AVAILABLE");
assert.match(waitlistNoticeText(owner.entries[0]),/доставка не подтверждена/);
assert.equal(foreign.entries.length,0);
console.log("REAL_SIGNED_NATIVE_WAITLIST_NOTICE_OK");
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-waitlist-notice-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);};
   await setCookie(fixture.owner);
   const page=await context.newPage();await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Лист ожидания"});
   await panel.getByText("Есть подходящее время. Проверьте актуальные предложения.",{exact:true}).waitFor();
   await panel.getByText(/почтовым сервисом; доставка не подтверждена/).waitFor();
   assert.equal(await panel.getByRole("button",{name:/Принять время/}).count(),1);
   await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
   await panel.getByText("Нет запросов ожидания.",{exact:true}).waitFor();
   assert.equal(await panel.getByText(/почтовым сервисом/).count(),0);
   assert.equal(await panel.getByRole("button",{name:/Принять время/}).count(),0);
   console.log("REAL_SIGNED_WEB_WAITLIST_NOTICE_OK",viewport.width);
  }finally{await context.close();}
 }
 }finally{await browser.close();}
}finally{await web.close();}
