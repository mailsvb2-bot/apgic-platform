import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {runNativeAcademyPurchaseEmulation} from "./native-purchase-foreground/run.mjs";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readNativeCoursePurchases,readNativePersonalCoursePurchases,readNativePersonalCourseOrder} from "../../mobile/src/mobile-academy-purchase.ts";
const api=process.env.APGIC_ACADEMY_RECOVERY_ORIGIN;
const fixture=JSON.parse(process.env.APGIC_ACADEMY_RECOVERY_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const active=fixture.phase==="ACCESS_ACTIVE";
const label=fixture.phase==="RESTORE_ELIGIBLE"?"Доступ ожидает автоматического восстановления по исходной подтверждённой покупке. Повторно платить не нужно.":fixture.phase==="ACCESS_REVOKED"?"Доступ к курсу отозван. Автоматическое восстановление недоступно.":"Доступ к курсу подтверждён.";
const session={baseURL:api,sessionCookie:fixture.owner};
const history=await readNativePersonalCoursePurchases(session,fixture.ownerID,"",()=>true);
assert.equal(history.orders[0].access_recovery_state,fixture.phase);assert.equal(history.orders[0].attempt_id,fixture.attempt);
const exact=await readNativePersonalCourseOrder(session,fixture.ownerID,fixture.order,()=>true);
assert.equal(exact.access_recovery_state,fixture.phase);assert.equal(exact.payment_verified,true);assert.ok(exact.capture_confirmed_at);assert.equal(exact.entitlement_active,active);
if(active||fixture.phase==="ACCESS_REVOKED")assert.equal(exact.entitlement_id,fixture.entitlement);else assert.equal(exact.entitlement_id,undefined);
await assert.rejects(readNativePersonalCourseOrder({baseURL:api,sessionCookie:fixture.foreign},fixture.ownerID,fixture.order,()=>true),error=>error?.status===403);
await assert.rejects(readNativePersonalCoursePurchases({baseURL:api,sessionCookie:fixture.foreign},fixture.foreignID,fixture.order,()=>true),error=>error?.status===404);
// Only the list transport is unavailable; the exact signed API is real.
const seen=[];
const listDown=async(url,init)=>{
 const path=new URL(String(url)).pathname;seen.push(path);
 if(path==="/v1/academy/bank/orders")return new Response(null,{status:503});
 return fetch(url,init);
};
await assert.rejects(readNativePersonalCoursePurchases(session,fixture.ownerID,"",()=>true,listDown),error=>error?.status===503);
const isolated=await readNativePersonalCourseOrder(session,fixture.ownerID,fixture.order,()=>true,listDown);
assert.equal(isolated.access_recovery_state,fixture.phase);
assert.deepEqual(seen,["/v1/academy/bank/orders","/v1/academy/bank/orders/"+fixture.order]);
console.log("REAL_NATIVE_ACADEMY_ACCESS_RECOVERY_OK",fixture.phase);
const web=await startOwnedNext({api,readyPath:"/personal",prefix:"apg-academy-recovery-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{if(active)await runNativeAcademyPurchaseEmulation(browser);for(const width of [390,1440]){
  const context=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{
   const setCookie=async cookie=>{const split=cookie.indexOf("=");await context.addCookies([{name:cookie.slice(0,split),value:cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await context.route("**/*",route=>{if(new URL(route.request().url()).origin!==tlsBase)return route.abort();if(new URL(route.request().url()).pathname.startsWith("/v1/academy/bank/orders"))assert.equal(route.request().method(),"GET");return route.continue()});
   await setCookie(fixture.owner);const page=await context.newPage();await page.goto(tlsBase+"/personal");
   const panel=page.getByRole("region",{name:"Мои покупки курсов"});await panel.getByText(fixture.courseTitle,{exact:true}).waitFor();await panel.getByRole("link",{name:"Детали исходной покупки"}).click();
   const detail=page.getByRole("region",{name:"Детали покупки курса"});await detail.getByText(label,{exact:true}).waitFor();
   await detail.getByText("Номер исходного заказа: "+fixture.order,{exact:true}).waitFor();await detail.getByText("Номер попытки оплаты для поддержки: "+fixture.attempt,{exact:true}).waitFor();await detail.getByText(/Подтверждённое списание:/).waitFor();await detail.getByText(/Фискальный чек не подтверждён/).waitFor();
   assert.equal(await detail.getByRole("link",{name:"Продолжить оплату"}).count(),0);assert.equal(await detail.getByRole("link",{name:"Перейти к курсу"}).count(),active?1:0);
   // Reopen the original order in a fresh page (same account, no local state).
   const fresh=await context.newPage();await fresh.goto(tlsBase+"/personal?course-order="+fixture.order+"#course-purchase-detail");await fresh.getByRole("region",{name:"Детали покупки курса"}).getByText(label,{exact:true}).waitFor();await fresh.close();
   // An original-order handoff in a new browser remains usable if the list
   // endpoint fails, without allowing the wrong owner or any write.
   await context.route("**/v1/academy/bank/orders",route=>route.fulfill({status:503,contentType:"application/json",body:"{}"}));
   const listDownPage=await context.newPage();
   try{
    await listDownPage.goto(tlsBase+"/personal?course-order="+fixture.order+"#course-purchase-detail");
    await listDownPage.getByRole("region",{name:"Детали покупки курса"}).getByText(label,{exact:true}).waitFor();
    await listDownPage.getByRole("region",{name:"Мои покупки курсов"}).getByRole("alert").first().waitFor();
    console.log("REAL_WEB_ACADEMY_EXACT_WITH_LIST_DOWN_OK",fixture.phase,width);
   }finally{await listDownPage.close();}
   await context.unroute("**/v1/academy/bank/orders");
   await setCookie(fixture.foreign);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await detail.getByText(fixture.courseTitle,{exact:true}).waitFor({state:"detached"});
   const foreign=await context.newPage();try{await foreign.goto(tlsBase+"/personal?course-order="+fixture.order+"#course-purchase-detail");await foreign.getByRole("region",{name:"Детали покупки курса"}).getByRole("alert").waitFor();assert.equal(await foreign.getByText(fixture.courseTitle,{exact:true}).count(),0)}finally{await foreign.close()}
   console.log("REAL_WEB_ACADEMY_ACCESS_RECOVERY_OK",fixture.phase,width);
  }finally{await context.close()}
 }}finally{await browser.close()}
}finally{await web.close();}
