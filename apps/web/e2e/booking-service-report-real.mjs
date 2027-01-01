import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readBookingReportJourney} from "../../../packages/contracts/src/booking-service-report.ts";
import {readPersonalSessionJSON} from "../../mobile/src/client-personal-session.ts";
const api=process.env.APGIC_BOOKING_REPORT_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_BOOKING_REPORT_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=(cookie,kind)=>readBookingReportJourney(fixture.booking,kind,(path,init)=>readPersonalSessionJSON({baseURL:api,sessionCookie:cookie},path,init??{},()=>true));
const first=await native(fixture.owner);
assert.equal(first.reports.length,1);assert.equal(first.reports[0].id,fixture.receipt);assert.equal(first.reports[0].state,"CONFIRMED");
await assert.rejects(native(fixture.foreign),/BOOKING_REPORT_DENIED/);
console.log("REAL_NATIVE_BOOKING_REPORT_READBACK_OK");
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-booking-report-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await setCookie(fixture.owner);const page=await context.newPage();await page.goto(tlsBase+"/bookings/"+fixture.booking);
   const panel=page.getByRole("region",{name:"Обращение по записи"});
   await panel.getByRole("button",{name:"Проверить обращения"}).click();
   await panel.getByText("Обращение рассмотрено: нарушение подтверждено",{exact:true}).waitFor();
   await panel.getByText("Номер обращения: "+fixture.receipt,{exact:true}).waitFor();
   if(viewport.width===1440){
    await panel.getByLabel("Тип обращения").selectOption("SAFETY_REPORT");
    await panel.getByRole("button",{name:"Зарегистрировать обращение"}).click();
   }
   await panel.getByText("Зарегистрировано, решение ещё не принято",{exact:true}).waitFor();
   assert.equal(await panel.getByText("private-synthetic-evidence",{exact:false}).count(),0);
   await context.clearCookies();await setCookie(fixture.foreign);
   await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
   await panel.getByRole("alert").waitFor();
   assert.equal(await panel.getByText("Номер обращения:",{exact:false}).count(),0);
   console.log("REAL_WEB_BOOKING_REPORT_JOURNEY_OK",viewport.width);
  }finally{await context.close()}
 }
 }finally{await browser.close()}
}finally{await web.close();}
const verified=await native(fixture.owner,"SAFETY_REPORT");
assert.equal(verified.reports.length,2);assert.equal(verified.reports.find(r=>r.kind==="SAFETY_REPORT").state,"RECEIVED");
console.log("REAL_NATIVE_BOOKING_REPORT_REPLAY_OK");
