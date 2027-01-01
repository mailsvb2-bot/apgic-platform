import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readOwnedOrderForBooking} from "../../mobile/src/mobile-booking-client.ts";
import {matchesConsultationResumeOption} from "../../../packages/contracts/src/consultation-checkout-resume.ts";
const api=process.env.APGIC_CHECKOUT_RESUME_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_CHECKOUT_RESUME_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const native=await readOwnedOrderForBooking({baseURL:api,sessionCookie:fixture.owner},fixture.booking);
assert.equal(native.payment_attempt_state,"CREATED");assert.equal(native.order_id,fixture.order);
const read=async()=>fetch(api+"/v1/slot-holds/"+fixture.hold+"/checkout-options",{headers:{Cookie:fixture.owner},cache:"no-store"});
const listed=await (await read()).json();
assert.equal(listed.options.length,1);
assert.ok(matchesConsultationResumeOption({id:fixture.hold,booking_id:fixture.booking,booking_state:"PENDING_PAYMENT",expires_at:fixture.expires},native,listed.options[0]));
await assert.rejects(readOwnedOrderForBooking({baseURL:api,sessionCookie:fixture.foreign},fixture.booking));
console.log("SIGNED_NATIVE_CHECKOUT_RESUME_OK");
const web=await startOwnedNext({api,readyPath:"/",prefix:"apg-checkout-resume-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try {
  for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
   const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
   try{
    const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
    await setCookie(fixture.owner);const page=await context.newPage();await page.goto(tlsBase+"/personal");
    const panel=page.getByRole("region",{name:"Управление резервом консультации"});
    await panel.getByRole("button",{name:"Проверить резервы"}).click();
    await panel.getByRole("link",{name:"Проверить и продолжить оформление"}).click();
    await page.getByRole("button",{name:"Продолжить оформление и оплату"}).click();
    await page.getByRole("button",{name:"Продолжить ранее начатую оплату"}).waitFor();
    assert.ok(await page.getByText("Заказ "+fixture.order+".",{exact:false}).count());
    // Never initiate actual bank action in browser; the isolated signed API
    // exercises the one-shot PSP handoff deterministically afterwards.
    await page.goto(tlsBase+"/bookings/"+fixture.booking);
    await page.getByRole("link",{name:"Проверить и продолжить ранее начатую оплату"}).waitFor();
    await context.clearCookies();await setCookie(fixture.foreign);
    await page.goto(tlsBase+"/?resume_hold="+fixture.hold);
    await page.getByText("Предыдущая запись недоступна для этой сессии.",{exact:false}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Продолжить ранее начатую оплату"}).count(),0);
    console.log("SIGNED_WEB_CHECKOUT_RESUME_OK",viewport.width);
   }finally{await context.close()}
  }
 }finally{await browser.close()}
}finally{await web.close();}
