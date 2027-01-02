import {runNativePurchaseForegroundEmulation} from "./native-purchase-foreground/run.mjs";
// Actual isolated signed PostgreSQL + production Next + desktop/mobile browser.
import assert from "node:assert/strict";
import {chromium} from "@playwright/test";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {readNativeConsultationPurchases,readNativeConsultationPurchaseExact} from "../../mobile/src/native-consultation-purchases.ts";
import {consultationPurchaseMayOpen,parseClientPersonalView,mergeUpcomingPage,mergeHistoryPage} from "../../../packages/contracts/src/client-personal.ts";
import {readPersonalSessionJSON,readPersonalUpcomingPage,resolvePersonalUpcomingFocus,readPersonalHistoryPage} from "../../mobile/src/client-personal-session.ts";
const api=process.env.APGIC_PURCHASE_HISTORY_TEST_ORIGIN, buyers=JSON.parse(process.env.APGIC_PURCHASE_HISTORY_TEST_BUYERS||"[]"),order=process.env.APGIC_PURCHASE_HISTORY_TEST_ORDER,booking=process.env.APGIC_PURCHASE_HISTORY_TEST_BOOKING;
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);assert.equal(buyers.length,2);
const web=await startOwnedNext({api,readyPath:"/personal",prefix:"apg-purchase-history-tls-"});
const {tlsBase}=web;
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 try{
  await runNativePurchaseForegroundEmulation(browser);
  for(const [index,buyer] of buyers.entries()){
   const native=await readNativeConsultationPurchases({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,"",()=>true);
   assert.equal(native.identity_id,buyer.identity);
   const exact=await readNativeConsultationPurchaseExact({baseURL:api,sessionCookie:buyer.cookie},buyer.identity,booking,()=>true);
   if(index===0){assert.equal(exact.order_id,order);assert.equal(consultationPurchaseMayOpen(exact),"ACTIVE");}
   else assert.equal(exact,null);
   if(index===1)await assert.rejects(readNativeConsultationPurchaseExact({baseURL:api,sessionCookie:buyer.cookie},buyers[0].identity,booking,()=>true),/SESSION_CHANGED/);
   console.log("REAL_NATIVE_EXACT_CONSULTATION_PURCHASE_OK",index);

   let historyTail=null;
   if(index===0){
    assert.equal(native.items.length,2);const paid=native.items.find(row=>row.order_id===order);
    assert.ok(paid);assert.equal(paid.booking_id,booking);assert.equal(paid.consultation_purchase.payment_verified,true);assert.equal(consultationPurchaseMayOpen(paid),"ACTIVE");
    assert.equal(consultationPurchaseMayOpen(native.items[0]),null);
    const session={baseURL:api,sessionCookie:buyer.cookie};
    const snapshot=parseClientPersonalView((await readPersonalSessionJSON(session,"/v1/client/personal",{},()=>true)).value);
    assert.equal(snapshot.upcoming.length,30);assert.ok(snapshot.next_upcoming_cursor);
    assert.equal(snapshot.upcoming.some(x=>x.booking_id===booking),false);
    const focused=await resolvePersonalUpcomingFocus(session,snapshot,booking,()=>true);
    assert.equal(focused.item.booking_id,booking);assert.equal(focused.item.consultation_purchase.payment_verified,true);
    const continued=await readPersonalUpcomingPage(session,buyer.identity,snapshot.next_upcoming_cursor,()=>true);
    assert.ok(mergeUpcomingPage(snapshot,continued).upcoming.some(x=>x.booking_id===booking));
    assert.equal(snapshot.history.length,20);assert.ok(snapshot.next_history_cursor);
    const history=await readPersonalHistoryPage(session,buyer.identity,snapshot.next_history_cursor,()=>true);
    const allHistory=mergeHistoryPage(snapshot,history,snapshot.next_history_cursor);
    assert.ok(allHistory.history.length>20);historyTail=history.history[0].booking_id;
   }else assert.equal(native.items.length,0);
   for(const viewport of [{width:390,height:844},{width:1440,height:900}]){
    const context=await browser.newContext({viewport,ignoreHTTPSErrors:true});
    const install=async b=>{const split=b.cookie.indexOf("=");await context.addCookies([{name:b.cookie.slice(0,split),value:b.cookie.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
    try{
     await install(buyer);const page=await context.newPage();
     await page.route("**/*",route=>new URL(route.request().url()).hostname==="127.0.0.1"?route.continue():route.abort());
     await page.goto(tlsBase+"/personal");
     if(index===0){
      const history=page.locator("section#personal-history");
      assert.equal(await history.locator(`a[href="/bookings/${historyTail}"]`).count(),0);
      await history.getByRole("button",{name:"Показать более ранние записи"}).click();
      await history.locator(`a[href="/bookings/${historyTail}"]`).waitFor();
      console.log("REAL_WEB_PERSONAL_HISTORY_CONTINUATION_OK",viewport.width);
     }
     const hub=page.getByRole("region",{name:"Мои покупки"});
     const panel=hub.getByRole("region",{name:"Мои заказы консультаций"});
     await panel.getByRole("button",{name:"Проверить заказы консультаций"}).click();
     if(index===0){
      const upcoming=page.getByRole("region",{name:"Предстоящие записи"}),later=upcoming.locator("a[href='/bookings/"+booking+"']");
      assert.equal(await later.count(),0);
      await upcoming.getByRole("button",{name:"Показать следующие записи"}).click();await later.waitFor();
      await later.locator("xpath=..").getByText("Оплата подтверждена").waitFor();
      const target=panel.locator("a[href='/bookings/"+booking+"']");
      await target.waitFor();const paid=target.locator("xpath=..");
      await paid.getByText("Оплата подтверждена").waitFor();
      await paid.getByText("Фискальный чек в APGIC не подтверждён.").waitFor();
      assert.equal(await panel.locator("li").count(),2);
      await target.click();await page.getByRole("region",{name:"Подтверждённое состояние записи"}).getByText("Запись подтверждена",{exact:true}).waitFor();
      await page.goto(tlsBase+"/personal");await panel.getByRole("button",{name:"Проверить заказы консультаций"}).click();await target.waitFor();
      await install(buyers[1]);await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
      await panel.getByRole("button",{name:"Проверить заказы консультаций"}).click();await panel.getByText("Заказов консультаций нет.").waitFor();assert.equal(await target.count(),0);
     }else{
      await panel.getByText("Заказов консультаций нет.").waitFor();assert.equal(await panel.getByRole("link",{name:"Открыть исходную запись"}).count(),0);
      await page.goto(tlsBase+"/bookings/"+booking);await page.getByText("Запись не найдена или не принадлежит вашему аккаунту.").waitFor();
     }
     console.log("REAL_WEB_CONSULTATION_PURCHASE_HISTORY_OK",index,viewport.width);
    }finally{await context.close()}
   }
   console.log("REAL_NATIVE_CONSULTATION_PURCHASE_HISTORY_OK",index);
  }
 }finally{await browser.close()}
}finally{await web.close();}
