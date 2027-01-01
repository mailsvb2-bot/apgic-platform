import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readOwnedBookingStatus} from "../../mobile/src/mobile-booking-client.ts";

const api=process.env.APGIC_BOOKING_ACTIVE_HANDOFF_ORIGIN,fixture=JSON.parse(process.env.APGIC_BOOKING_ACTIVE_HANDOFF_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-active-handoff-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{for(const width of [390,1440]){
  const f=fixture[width],session={baseURL:api,sessionCookie:f.owner};
  assert.equal((await readOwnedBookingStatus(session,f.booking)).state,"HELD");
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const split=f.owner.indexOf("=");await c.addCookies([{name:f.owner.slice(0,split),value:f.owner.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}]);
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());
   const p=await c.newPage();p.setDefaultTimeout(15000);const writes=[];
   p.on("request",r=>{if(new URL(r.url()).pathname.startsWith("/v1/")&&r.method()!=="GET")writes.push([r.method(),new URL(r.url()).pathname]);});
   await p.goto(tlsBase+"/?resume_hold="+f.hold);
   const startOptions=p.waitForResponse(r=>new URL(r.url()).pathname==="/v1/slot-holds/"+f.hold+"/checkout-options");
   await p.getByRole("button",{name:"Продолжить оформление и оплату"}).click();
   assert.ok(!(await startOptions).ok()); // real server: bank disabled
   await p.getByRole("heading",{name:"Слот удерживается"}).waitFor();
   const refreshOptions=p.waitForResponse(r=>new URL(r.url()).pathname==="/v1/slot-holds/"+f.hold+"/checkout-options");
   await p.getByRole("button",{name:"Проверить статус брони"}).click();
   assert.ok(!(await refreshOptions).ok());
   const active=p.getByRole("region",{name:"Слот удерживается"});
   const link=active.getByRole("link",{name:"Проверить запись и оплату"});
   await link.waitFor();assert.equal(await link.getAttribute("href"),"/bookings/"+f.booking);
   assert.equal(await p.getByText("Последний известный статус").count(),0);
   assert.equal(await p.locator(".payment-options button").count(),0);
   await link.click();await p.getByRole("heading",{name:"Время временно удерживается"}).waitFor();
   await p.getByText("Заказ на оплату ещё не создан либо недоступен. Подтверждения списания нет.",{exact:true}).waitFor();
   const reservations=p.getByRole("region",{name:"Управление резервом консультации"});
   await reservations.getByRole("button",{name:"Проверить резервы"}).click();
   await reservations.getByRole("button",{name:"Снять неоплаченный резерв"}).click();
   await p.getByRole("heading",{name:"Запись отменена"}).waitFor();
   assert.equal((await readOwnedBookingStatus(session,f.booking)).state,"CANCELLED");
   assert.deepEqual(writes,[["POST","/v1/client/reservations/"+f.hold+"/withdrawal"]]);
   console.log("REAL_WEB_ACTIVE_BOOKING_DETAIL_HANDOFF_OK",width);
  }finally{await c.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
